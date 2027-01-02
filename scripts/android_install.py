"""Only invoked for an explicitly requested, held Android installation."""
import hashlib
import os
from pathlib import Path
import re
import stat
import subprocess
import tempfile

from mobile_package import APP, RELEASE_CERT_SHA256, certificate, check_upgrade, inspect_apk, require


class InstallPending(ValueError):
    """The Android installer may still be waiting after the ADB client exits."""


def adb(*args, payload=None):
    # Never propagate a CalledProcessError with the device identifier or raw logs.
    try:
        proc = subprocess.run(["adb", *args], capture_output=True, input=payload,
                              text=payload is None, timeout=180)
    except subprocess.TimeoutExpired:
        if payload is not None:
            raise InstallPending("ADB 安装超时，保留安装占用；请核实手机安装状态后由原持有者结束会话") from None
        raise ValueError("ADB 超时，请核实设备端状态和安装占用") from None
    stdout, stderr = proc.stdout, proc.stderr
    if payload is not None:
        stdout, stderr = stdout.decode(errors="replace"), stderr.decode(errors="replace")
    if "INSTALL_FAILED_UPDATE_INCOMPATIBLE" in stdout + stderr:
        raise ValueError("设备签名冲突，已停止，保留原应用和数据")
    require(proc.returncode == 0, "ADB 命令失败，请检查设备连接、授权及安装状态")
    return stdout.strip()


def select_device(serial):
    lines = adb("devices", "-l").splitlines()
    require(lines and lines[0].startswith("List of devices attached"), "ADB 列表异常")
    devices = [line.split() for line in lines[1:] if line.strip()]
    require(devices, "没有连接的 Android 设备")
    require(serial is not None or len(devices) == 1, "多台设备，请由用户指定 --device")
    matches = [d for d in devices if serial is None or d[0] == serial]
    require(len(matches) == 1 and len(matches[0]) >= 2, "指定设备不存在或不唯一")
    name, state, *props = matches[0]
    require(state != "offline", "设备离线")
    require(state == "device", "设备未授权或不可用")
    ids = [x[13:] for x in props if x.startswith("transport_id:")]
    require(len(ids) == 1 and re.fullmatch("[1-9][0-9]*", ids[0]), "需要支持 transport_id 的 ADB")
    transport = ("-t", ids[0])
    require(adb(*transport, "get-serialno") == name, "设备连接已改变")
    require(not name.startswith("emulator-") and adb(*transport, "shell", "getprop", "ro.kernel.qemu") != "1",
            "此入口仅用于 Android 真机")
    require("arm64-v8a" in adb(*transport, "shell", "getprop", "ro.product.cpu.abilist").split(","),
            "设备不支持 arm64-v8a")
    return transport


def installed(transport, dest):
    lines = adb(*transport, "shell", "pm", "list", "packages", "-f", APP).splitlines()
    require(all(line.startswith("package:") for line in lines), "无法核实设备包列表")
    paths = [line[8:].rsplit("=", 1)[0] for line in lines if line.endswith("=" + APP)]
    if not paths:
        return False
    require(len(paths) == 1 and re.fullmatch(r"/data/app/[\w./=+~-]+/base\.apk", paths[0])
            and ".." not in paths[0], "设备 APK 路径异常")
    adb(*transport, "pull", paths[0], str(dest))
    return True


def install(booking, serial, file_hash):
    apk = Path(booking["paths"][0])
    item = booking["artifacts"][0]
    expected = item["sha256"]
    # Keep the exact bytes for the entire handoff. Neither adb nor the device
    # reopens a mutable local path after the signer and hash checks.
    fd = os.open(apk, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as f:
        st = os.fstat(fd)
        require(stat.S_ISREG(st.st_mode) and st.st_nlink == 1 and st.st_size == item["size"],
                "本次 APK 类型或大小异常")
        payload = f.read(st.st_size + 1)
    require(len(payload) == st.st_size and hashlib.sha256(payload).hexdigest() == expected,
            "本次 APK 已变化")
    with tempfile.TemporaryDirectory() as tmp:
        copy = Path(tmp) / "verified.apk"
        with copy.open("xb") as f:
            f.write(payload)
        release = booking["type"] == "ci-release"
        if release:
            signer = inspect_apk(copy, booking["version"], debug=False)
            require(signer == RELEASE_CERT_SHA256 and expected == booking["ci"]["apk_sha256"],
                    "CI 发布证书或 APK 摘要不符")
        else:
            signer = inspect_apk(copy, booking["version"])
        require(file_hash(copy) == expected, "签名核验期间 APK 已变化")
        transport = select_device(serial)
        old = Path(tmp) / "old.apk"
        present = installed(transport, old)
        require(present or not release, "CI 验收仅允许覆盖已安装的同签名发布版")
        if present:
            require(certificate(old, not release) == signer, "已有应用签名不同，禁止覆盖")
            if release:
                check_upgrade(old, booking["version"])
        current = apk.lstat()
        require(os.path.samestat(st, current) and st.st_ctime_ns == current.st_ctime_ns,
                "安装前 APK 已变化")
        response = adb(*transport, "shell", "-T", "pm", "install", "-r", "-S", str(len(payload)),
                       payload=payload)
        require("Success" in response.splitlines(), "ADB 未确认安装成功")
        new = Path(tmp) / "new.apk"
        require(installed(transport, new) and file_hash(new) == expected,
                "设备端 APK 与本次构建不一致或无法读回")
    return dict(id=booking["id"], target=booking["target"], installation="verified", held=True,
                sha256=expected)
