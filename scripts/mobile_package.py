"""Inspect the fixed Xiaomu mobile targets with the project's native tools."""
import os
from pathlib import Path
import plistlib
import re
import shutil
import subprocess
import tempfile
import zipfile

APP = "dev.arixbit.xiaomu"
# Public signing certificate verified against the published v0.1.16 APK.
RELEASE_CERT_SHA256 = "9c1528726d20398b2ed7896157caa82a12cd7204660bbeb53c5f53fda70cf78b"
ANDROID = "android-arm64"
DEVICE = "ios-arm64"
SIM = "ios-simulator"


def require(ok, message):
    if not ok:
        raise ValueError(message)


def android_tools():
    for root in (os.getenv("ANDROID_HOME"), os.getenv("ANDROID_SDK_ROOT"),
                 Path.home() / "Library/Android/sdk", Path.home() / "Android/Sdk"):
        if root and (Path(root) / "platforms").is_dir():
            tools = Path(root) / "build-tools"
            versions = [p for p in tools.iterdir() if re.fullmatch(r"\d+\.\d+\.\d+", p.name)]
            if versions:
                return max(versions, key=lambda p: tuple(map(int, p.name.split("."))))
    raise ValueError("需要已有 Android SDK build-tools 和 JDK")


def output(*cmd):
    proc = subprocess.run(cmd, capture_output=True, text=True, timeout=120)
    require(proc.returncode == 0, f"{Path(cmd[0]).name} 校验失败，请检查工具链与包内容")
    return proc.stdout


def certificate(apk, debug):
    report = output(android_tools() / "apksigner", "verify", "--print-certs", apk)
    fingerprints = re.findall(r"^Signer #\d+ certificate SHA-256 digest: ([a-fA-F0-9]{64})$", report, re.M)
    require(len(fingerprints) == 1 and "Signer #1 certificate DN: " in report, "APK 签名缺失或有多个签名者")
    is_debug = re.search(r"^Signer #1 certificate DN: .*CN=Android Debug(?:,|$)", report, re.M)
    require(bool(is_debug) == debug, "APK 签名类型不匹配，停止操作")
    return fingerprints[0].lower()


def version_code(version):
    return max(1, sum(int(n) * factor for n, factor in zip(version.split("."), (10000, 100, 1))))


def check_upgrade(old, version):
    manifest = output(android_tools() / "aapt", "dump", "badging", old)
    package = re.match(r"package: name='([^']+)' versionCode='(\d+)' versionName='(\d+\.\d+\.\d+)'", manifest)
    require(package and package[1] == APP and "application-debuggable" not in manifest,
            "无法确认原应用版本或发布类型")
    require(int(package[2]) <= version_code(version) and
            tuple(map(int, package[3].split("."))) <= tuple(map(int, version.split("."))), "禁止降级安装")


def inspect_apk(apk, version, debug=True):
    manifest = output(android_tools() / "aapt", "dump", "badging", apk)
    require(manifest.startswith(f"package: name='{APP}' ") and
            f" versionName='{version}'" in manifest.splitlines()[0], "APK 包名或版本不符")
    require(f" versionCode='{version_code(version)}'" in manifest.splitlines()[0], "APK versionCode 不符")
    require("native-code: 'arm64-v8a'" in manifest.splitlines(), "APK 必须仅含 arm64-v8a")
    require(debug or "application-debuggable" not in manifest, "拒绝 debuggable 发布包")
    with zipfile.ZipFile(apk) as z:
        libs = [n for n in z.namelist() if n.startswith("lib/") and not n.endswith("/")]
        require(len(libs) == len(set(libs)) and all("lib/arm64-v8a/" + name in libs for name in
                ("libmygoapp.so", "libmpv.so", "libmpv_bridge.so")), "APK 原生库不完整")
        for name in libs:
            with z.open(name) as f:
                header = f.read(20)
            require(re.fullmatch(r"lib/arm64-v8a/[^/]+\.so", name)
                    and header[:6] == b"\x7fELF\x02\x01" and header[18:] == b"\xb7\0",
                    "APK 原生库架构不匹配")
    return certificate(apk, debug)


def check_plist(info, version):
    require(info["CFBundleIdentifier"] == APP and info["CFBundleShortVersionString"] == version
            and info["CFBundleExecutable"] == "Xiaomu", "iOS 标识或版本不符")


def inspect_ipa(path, version, *, native=False):
    # mygo-ios.sh runs the native checks on local builds. Archives arrive separately.
    with zipfile.ZipFile(path) as z:
        names = z.namelist()
        require(len(names) == len(set(names)) and not any(
            "_CodeSignature" in n or n.endswith((".mobileprovision", ".entitlements")) for n in names
        ), "预期未签名 IPA")
        prefix = "Payload/Xiaomu.app/"
        info = plistlib.loads(z.read(prefix + "Info.plist"))
        check_plist(info, version)
        binaries = ("Xiaomu", "Frameworks/Libmpv.framework/Libmpv",
                    "Frameworks/Mobilempv.framework/Mobilempv")
        for name in binaries:
            require(z.getinfo(prefix + name).file_size > 0, "IPA 文件不完整")
        if native:
            launch = info.get("UILaunchScreen", {})
            require(launch.get("UIColorName") == "LaunchBackground"
                    and launch.get("UIImageName") == "LaunchImage", "IPA 启动资源异常")
            with tempfile.TemporaryDirectory() as tmp:
                for name in binaries:
                    binary = Path(tmp) / Path(name).name
                    with z.open(prefix + name) as src, binary.open("xb") as dst:
                        shutil.copyfileobj(src, dst)
                    require(output("xcrun", "lipo", "-archs", binary).strip() == "arm64"
                            and re.search(r"platform +IOS\s*$",
                                          output("xcrun", "vtool", "-show-build", binary), re.M),
                            "需要 iOS 真机 arm64 程序和框架")
                    signature = subprocess.run(["codesign", "-dv", binary], capture_output=True,
                                               text=True, timeout=120)
                    require(signature.returncode != 0 and "code object is not signed at all"
                            in signature.stderr, "无法确认 IPA 未签名")
                require("path @executable_path/Frameworks " in output("otool", "-l", Path(tmp) / "Mobilempv"),
                        "IPA 缺少播放器框架查找路径")


def simulator_arch(app):
    cpu = output("xcrun", "lipo", "-archs", app / "Xiaomu").strip()
    require(cpu in ("arm64", "x86_64"), "模拟器主程序架构异常")
    return "arm64" if cpu == "arm64" else "amd64"


def inspect_simulator(app, version):
    check_plist(plistlib.loads((app / "Info.plist").read_bytes()), version)
    output("codesign", "--verify", "--deep", "--strict", app)
    for binary in (app / "Xiaomu", app / "Frameworks/Mobilempv.framework/Mobilempv",
                   app / "Frameworks/Libmpv.framework/Libmpv"):
        require(re.search(r"platform +IOSSIMULATOR\s*$", output("xcrun", "vtool", "-show-build", binary), re.M),
                "需要 iOS 模拟器架构")


def simulator_files():
    files = {"Xiaomu", "Info.plist", "Assets.car", "PrivacyInfo.xcprivacy", "_CodeSignature/CodeResources",
             "AppIcon60x60@2x.png", "AppIcon76x76@2x~ipad.png"}
    files.update(str(p.relative_to("resources")) for p in Path("resources").rglob("*")
                 if p.is_file() and not p.name.startswith("."))
    for name in ("Mobilempv", "Libmpv"):
        files.update(f"Frameworks/{name}.framework/{item}" for item in
                     (name, "Info.plist", "_CodeSignature/CodeResources"))
    files.add("Frameworks/Libmpv.framework/Modules/module.modulemap")
    files.update("Frameworks/Libmpv.framework/Headers/mpv/" + h for h in
                 ("client.h", "stream_cb.h", "render_gl.h", "render.h"))
    return {"Xiaomu.app/" + n for n in files}
