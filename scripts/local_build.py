"""Local POSIX packaging. Rotation retires records without deleting user files."""
import argparse
from contextlib import contextmanager, ExitStack
import datetime
import hashlib
import io
import json
import os
from pathlib import Path
import plistlib
import re
import secrets
import signal
import shutil
import stat
import subprocess
import sys
import uuid
import zipfile

from build_lock import locked, workspace_lock
from mobile_package import (ANDROID, APP, DEVICE, RELEASE_CERT_SHA256, SIM, inspect_apk, inspect_ipa,
                            inspect_simulator, require, simulator_arch, simulator_files)

PROJECT = "xiaomu-mobile"
GITHUB_REPO = "arixbit/xiaomu-mobile"
TARGETS = [ANDROID, DEVICE, SIM]
ID = re.compile("[0-9a-f]{32}")
HASH = re.compile("[0-9a-f]{64}")
DIR_FLAGS = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW
RESERVATION = "xiaomu-install.json"
PUBLICATION = ".publish.json"


def git(*args):
    return subprocess.check_output(["git", *args], text=True, timeout=30).strip()


def config(path):
    try:
        path.lstat()
    except FileNotFoundError:
        return None, 2
    require(stat.S_ISREG(path.lstat().st_mode), "build.env 必须为普通文件")
    values = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        if not line.strip() or line.lstrip().startswith("#"):
            continue
        key, sep, value = line.partition("=")
        require(sep and key in ("XIAOMU_STORAGE_ROOT", "XIAOMU_TEST_KEEP")
                and key not in values, "build.env 字段无效或重复")
        values[key] = value
    raw = values.get("XIAOMU_STORAGE_ROOT", "")
    require(re.fullmatch(r"/Volumes/[\w .-]+", raw) and Path(raw).name not in ("", ".", "..")
            and Path(raw).parent == Path("/Volumes"), "需要 /Volumes 下的单独挂载卷")
    keep = values.get("XIAOMU_TEST_KEEP", "2")
    require(re.fullmatch("[1-9][0-9]*", keep), "XIAOMU_TEST_KEEP 必须为正整数")
    return Path(raw), int(keep)


def volume(root, common):
    require(sys.platform == "darwin" and root.resolve(strict=True) == root
            and os.path.ismount(root), "外置卷未挂载或路径异常")
    info = plistlib.loads(subprocess.check_output(
        ["/usr/sbin/diskutil", "info", "-plist", root], timeout=15))
    require(info.get("MountPoint") == str(root) and info.get("VolumeName") == root.name
            and info.get("FilesystemType") == "apfs" and info.get("Internal") is False
            and info.get("WritableVolume") is True and os.access(root, os.W_OK),
            "需要同名、可写、外置的 APFS 挂载卷")
    identity = str(uuid.UUID(info["VolumeUUID"]))
    pin = common / "xiaomu-storage.uuid"
    with locked(common / "xiaomu-storage.lock"):
        if not os.path.lexists(pin):
            with pin.open("x") as f:
                f.write(identity)
        require(stat.S_ISREG(pin.lstat().st_mode) and pin.read_text() == identity,
                "外置卷 UUID 与本仓库首次使用记录不符")


def mkdirs(root, *parts):
    device = root.stat().st_dev
    for part in parts:
        require(re.fullmatch(r"[a-zA-Z0-9_.-]+", part) and part not in (".", ".."), "非法路径")
        root = root / part
        root.mkdir(mode=0o700, exist_ok=True)
        s = root.lstat()
        require(stat.S_ISDIR(s.st_mode) and s.st_dev == device, f"拒绝链接或跨卷目录 {root}")
    return root


def storage(root, out, release=False):
    if root is None:
        return mkdirs(Path.cwd(), out, "archives" if release else "tests")
    volume(root, Path(git("rev-parse", "--git-common-dir")))
    return mkdirs(root, "Releases" if release else "Builds", PROJECT)


def digest(f):
    h = hashlib.sha256()
    for chunk in iter(lambda: f.read(1024 * 1024), b""):
        h.update(chunk)
    return h.hexdigest()


def file_hash(path):
    require(stat.S_ISREG(path.lstat().st_mode) and path.stat().st_size, f"文件为空或异常 {path}")
    with path.open("rb") as f:
        return digest(f)


def installers(target, version):
    return [{ANDROID: f"xiaomu-{version}.apk", DEVICE: f"xiaomu-{version}.ipa",
             SIM: "Xiaomu.app"}[target]]


def artifact(entries, target, version):
    name = installers(target, version)[0]
    path = target + "/" + name
    if target == SIM:
        # Stable digest of the app's relative names and bytes, independent of inodes.
        files = sorted((n[len(path)+1:], e) for n, e in payload(entries).items()
                       if n.startswith(path + "/") and len(e) == 4)
        require(files, "模拟器应用为空")
        size = sum(e[1] for _, e in files)
        sha = hashlib.sha256("".join(f"{e[3]}  {n}\n" for n, e in files).encode()).hexdigest()
    else:
        _, size, _, sha = entries[path]
    require(size > 0, "空安装包")
    return dict(name=name, path=path, size=size, sha256=sha)


def checksums(entries):
    return "".join(f"{entry[3]}  {name}\n" for name, entry in sorted(payload(entries).items())
                   if len(entry) == 4 and name not in ("build-info.json", "SHA256SUMS")).encode()


def run_build(command, env, lock):
    # Keep the worktree lock through shutdown, including the shell's children.
    with subprocess.Popen(command, env=env, stdout=sys.stderr, start_new_session=True, **lock) as proc:
        try:
            if proc.wait(timeout=1800):
                raise ValueError("移动端构建失败")
        except (KeyboardInterrupt, subprocess.TimeoutExpired):
            try:
                os.killpg(proc.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            proc.wait()
            raise


def write_new(parent, name, data, *, before_write=None):
    fd = os.open(name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600, dir_fd=parent)
    with os.fdopen(fd, "wb") as f:
        if before_write:
            before_write()
        f.write(data)
        f.flush()
        attached(parent, name, fd)


def native_parent(store, folder, create=False):
    """Private, same-volume native output. Never recursively clean a replaced path."""
    parent = store.pin(folder.parent)
    for name in (".native", folder.name):
        store.check()
        if create:
            try:
                os.mkdir(name, 0o700, dir_fd=parent)
            except FileExistsError:
                pass
        elif not exists_at(parent, name):
            return None
        child = store.enter_context(directory_at(parent, name))
        st = os.fstat(child)
        require(st.st_uid == os.geteuid() and not st.st_mode & 0o077, "原生工作目录不私有")
        store.links.append((parent, name, child))
        parent = child
    return parent


def build(stage, target, version, lock, root, store):
    env = os.environ.copy()
    for key in list(env):
        if key.startswith(("MYGO_ANDROID_", "ANDROID_KEY", "ORG_GRADLE_PROJECT_mygoKey",
                           "MYGO_UPDATER_", "XIAOMU_UPDATE_", "XIAOMU_LOCAL_")):
            del env[key]
    env.update(GOWORK="off", XIAOMU_LOCAL_TEST="1", XIAOMU_WORKSPACE_LOCKED="1")
    if root is not None:
        require(store.folder == root / "Builds" / PROJECT / target, "存储配置已变化")
        volume(root, Path(git("rev-parse", "--git-common-dir")))
        cache = mkdirs(root, "DevCache", target.split("-")[0], PROJECT)
        env["XIAOMU_LOCAL_TMP"] = str(cache)
    if target == ANDROID:
        cmd = ["sh", "scripts/mygo-android.sh", "build", "-platform", "android/arm64"]
    else:
        cmd = ["sh", "scripts/mygo-ios.sh"]
        if target == SIM:
            cmd.append("simulator")
    store.check()
    run_build([*cmd, "-o", stage], env, lock)
    store.check()
    if target == ANDROID:
        require(not exists_at(store.stage, target), "Android 输出目标已存在")
        os.rename("android", target, src_dir_fd=store.stage, dst_dir_fd=store.stage)
        store.check()
    entries = inventory(store.stage)
    check_layout(entries, target, version)
    item = artifact(entries, target, version)
    path = stage / item["path"]
    if target == ANDROID:
        inspect_apk(path, version)
    elif target == DEVICE:
        inspect_ipa(path, version)
        require((path.parent / "SHA256SUMS").read_text() == f"{item['sha256']}  {path.name}\n",
                "IPA SHA256SUMS 不符")
    else:
        inspect_simulator(path, version)
    # No updates configuration means MyGo does not emit root checksums.
    store.check()
    write_new(store.stage, "SHA256SUMS", checksums(entries))
    store.check()
    return [item]


def scan_tree(fd, *, allow_finder=True):
    """Hash all files, then revisit the entire tree including earlier subdirectories."""
    entries = {}
    device = os.fstat(fd).st_dev

    def identity(s):
        return (s.st_dev, s.st_ino, s.st_mode, s.st_nlink, s.st_size, s.st_mtime_ns, s.st_ctime_ns)

    def members(parent):
        names = sorted(os.listdir(parent))
        if allow_finder and ".DS_Store" in names:
            s = os.stat(".DS_Store", dir_fd=parent, follow_symlinks=False)
            require(s.st_dev == device, "跨卷文件")
            require(stat.S_ISREG(s.st_mode) and s.st_nlink == 1, "Finder 元数据类型异常")
            names.remove(".DS_Store")
        return names

    def walk(parent, prefix, hashing, marks):
        names = members(parent)
        for name in names:
            path = prefix + name
            s = os.stat(name, dir_fd=parent, follow_symlinks=False)
            require(s.st_dev == device, "跨卷文件")
            if stat.S_ISDIR(s.st_mode):
                # Finder may change directory times. Compare the actual member set.
                marks[path] = (s.st_dev, s.st_ino, s.st_mode)
                with directory_at(parent, name) as child:
                    require(os.path.samestat(s, os.fstat(child)), "目录已替换")
                    if hashing:
                        entries[path] = [s.st_ino]
                    walk(child, path + "/", hashing, marks)
                    attached(parent, name, child)
                continue
            require(stat.S_ISREG(s.st_mode) and s.st_nlink == 1, f"拒绝链接或特殊文件 {path}")
            marks[path] = identity(s)
            if hashing:
                fd = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=parent)
                with os.fdopen(fd, "rb") as f:
                    require(identity(s) == identity(os.fstat(fd)), "文件已替换")
                    entries[path] = [s.st_ino, s.st_size, s.st_mtime_ns, digest(f)]
                    require(identity(s) == identity(os.fstat(fd)), "读取期间文件发生变化")
                    attached(parent, name, fd)
        require(members(parent) == names, "扫描期间目录内容发生变化")

    before = {}
    walk(fd, "", True, before)

    def recheck():
        after = {}
        walk(fd, "", False, after)
        require(before == after, "扫描期间已读文件或目录发生变化")

    recheck()
    return entries, recheck


def inventory(fd, *, allow_finder=True):
    return scan_tree(fd, allow_finder=allow_finder)[0]


def payload(entries):
    # Finder metadata must pass the same type and volume checks before exclusion.
    return {path: entry for path, entry in entries.items() if Path(path).name != ".DS_Store"}


def check_layout(entries, target, version):
    # Only enroll expected files in the build.
    if target == SIM:
        allowed = simulator_files()
    elif target == ANDROID:
        allowed = {f"xiaomu-{version}.apk", f"xiaomu-{version}.aab"}
    else:
        allowed = {f"xiaomu-{version}.ipa", "SHA256SUMS"}
    paths = {target + "/" + name for name in allowed}
    dirs = {str(p) for name in paths for p in Path(name).parents}
    for name, details in payload(entries).items():
        require(name in (dirs if len(details) == 1 else paths | {"build-info.json", "SHA256SUMS"}),
                f"发现未识别的构建文件，停止登记 {name}")


def snapshot(entries):
    require("build-info.json" in entries, "缺少构建记录")
    return hashlib.sha256(json.dumps(payload(entries), sort_keys=True).encode()).hexdigest()


def open_directory(path):
    """Reject links even in ancestors replaced while an agent waited for a lock."""
    fd = os.open("/", DIR_FLAGS)
    try:
        for part in path.relative_to("/").parts:
            require(part != "..", "非法目录")
            child = os.open(part, DIR_FLAGS, dir_fd=fd)
            os.close(fd)
            fd = child
        return fd
    except BaseException:
        os.close(fd)
        raise


def exists_at(parent, name):
    try:
        os.stat(name, dir_fd=parent, follow_symlinks=False)
        return True
    except FileNotFoundError:
        return False


@contextmanager
def directory_at(parent, name):
    fd = os.open(name, DIR_FLAGS, dir_fd=parent)
    try:
        require(os.fstat(fd).st_dev == os.fstat(parent).st_dev, "跨卷目录")
        yield fd
    finally:
        os.close(fd)


def attached(parent, name, fd):
    current = os.stat(name, dir_fd=parent, follow_symlinks=False)
    require(os.path.samestat(os.fstat(fd), current)
            and (stat.S_ISDIR(current.st_mode) or current.st_nlink == 1), "目录或文件身份已变化")


class StorageChanged(RuntimeError):
    """Loss of the locked path must abort the transaction, even after commit."""


class Storage(ExitStack):
    """Keep both directory ancestry and lock identities alive until commit."""

    def __init__(self):
        super().__init__()
        self.links = []

    def pin(self, path):
        fd = os.open("/", DIR_FLAGS)
        self.callback(os.close, fd)
        for name in path.absolute().relative_to("/").parts:
            require(name != "..", "非法目录")
            child = os.open(name, DIR_FLAGS, dir_fd=fd)
            self.callback(os.close, child)
            self.links.append((fd, name, child))
            fd = child
        return fd

    def lock(self, parent, name):
        self.check()
        fd = self.enter_context(locked(name, dir_fd=parent))
        self.links.append((parent, name, fd))
        self.check()

    def check(self):
        try:
            for parent, name, fd in self.links:
                attached(parent, name, fd)
        except (OSError, ValueError) as exc:
            raise StorageChanged("存储目录或锁文件已变化，停止操作，核查原目录与索引") from exc


class CheckedName(os.PathLike):
    """Resolve a destructive operation's basename only while still attached."""

    def __init__(self, name, check):
        self.name = name
        self.check = check

    def __fspath__(self):
        self.check()
        return self.name


def review_expired(store, row):
    """Only inspect an expired ID. Even a pinned directory can be moved before unlink."""
    key = row["id"]
    require(not row["held"] and "inode" in row, "拒绝检查未登记或仍保留的包")
    store.check()
    if "quarantine" in row:
        box = ".cleanup-" + row["quarantine"]
        require(not exists_at(store.fd, box), "历史隔离目录仍在，请人工核查，未删除文件")
    with directory_at(store.fd, key) as root:
        require(os.fstat(root).st_ino == row["inode"], "构建目录已替换")
        require(snapshot(inventory(root)) == row["snapshot"], "清单不一致，保留整个目录")
        attached(store.fd, key, root)
    store.check()


def read_record(parent, name):
    fd = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=parent)
    with os.fdopen(fd, "rb") as f:
        s = os.fstat(fd)
        require(stat.S_ISREG(s.st_mode) and s.st_nlink == 1 and s.st_dev == os.fstat(parent).st_dev,
                "记录文件异常")
        data = f.read()
        attached(parent, name, fd)
        return data


def read_json(parent, name):
    return json.loads(read_record(parent, name))


def read_index(folder, parent=None):
    if parent is None:
        fd = open_directory(folder)
        try:
            return read_index(folder, fd)
        finally:
            os.close(fd)
    if not exists_at(parent, "index.json"):
        return []
    return parse_index(folder, read_json(parent, "index.json"))


def parse_index(folder, data):
    owner = f"{PROJECT}/{folder.name}"
    legacy = data["owner"] == owner + "/v1"
    require(legacy or data["owner"] in (owner + "/v2", owner + "/v3"), "索引归属异常")
    rows = data["builds"]
    seen = set()
    for row in rows:
        key = row["id"]
        require(ID.fullmatch(key) and key not in seen and type(row["held"]) is bool
                and HASH.fullmatch(row["snapshot"]), "构建索引损坏")
        if legacy:
            require(set(row) == {"id", "held", "snapshot"}, "旧版索引字段异常")
            row.update(holds=[], legacy=row["held"])
        require("inode" not in row or (type(row["inode"]) is int and row["inode"] > 0),
                "构建目录身份异常")
        require("quarantine" not in row or ("cleanup" in row and ID.fullmatch(row["quarantine"])),
                "隔离记录异常")
        require("box_inode" not in row or ("quarantine" in row and type(row["box_inode"]) is int
                                            and row["box_inode"] > 0), "隔离目录身份异常")
        require("emptied" not in row or ("box_inode" in row and row["emptied"] is True),
                "清理阶段异常")
        holds = row["holds"]
        require(isinstance(holds, list) and all(HASH.fullmatch(h) for h in holds)
                and len(set(holds)) == len(holds) and type(row["legacy"]) is bool
                and row["held"] == bool(holds or row["legacy"])
                and ("installing" not in row or row["installing"] in holds)
                and ("session" not in row or ("installing" in row and ID.fullmatch(row["session"])))
                and ("cleanup" not in row or (row["cleanup"] in ("queued", "blocked", "deferred")
                                              and not row["held"])), "保留或清理状态异常")
        seen.add(key)
    return rows


def index_bytes(store, rows):
    ids = [row["id"] for row in rows if not row.get("cleanup")] + [None, None]
    data = dict(owner=f"{PROJECT}/{store.folder.name}/v3", latest=ids[0], previous=ids[1], builds=rows)
    return json.dumps(data).encode()


def save(store, rows, before_commit=None):
    def check_index():
        if before_commit:
            before_commit()
        # A scan may take seconds. Compare the original index *after* the scan.
        require(current_index(store) == store.index, "写入前旧索引发生变化")

    data = index_bytes(store, rows)
    atomic_json(store, store.fd, "index.json", data, check_index)
    store.index = data


def atomic_json(store, parent, name, data, before_commit=None):
    tmp = "." + name + "-" + uuid.uuid4().hex
    store.check()
    fd = os.open(tmp, os.O_CREAT | os.O_EXCL | os.O_WRONLY | os.O_NOFOLLOW, 0o600, dir_fd=parent)
    with os.fdopen(fd, "wb") as f:
        f.write(data if isinstance(data, bytes) else json.dumps(data).encode())
        f.flush()
        os.fsync(fd)

        def check_tmp():
            store.check()
            if before_commit:
                before_commit()
                store.check()
            attached(parent, tmp, fd)

        os.replace(CheckedName(tmp, check_tmp), name, src_dir_fd=parent, dst_dir_fd=parent)
        store.check()
        attached(parent, name, fd)


def check_published(store, row, finalize=None):
    with directory_at(store.fd, row["id"]) as root:
        require(os.fstat(root).st_ino == row["inode"], "提交索引时目录已替换")
        entries, recheck = scan_tree(root)
        require(snapshot(entries) == row["snapshot"], "提交索引时构建已变化")
        attached(store.fd, row["id"], root)
        store.check()
        if finalize:
            def validate():
                recheck()
                attached(store.fd, row["id"], root)
                store.check()

            finalize(validate)
            validate()  # Also reject changes observed on return from the commit.


def current_index(store):
    if exists_at(store.fd, "index.json"):
        return read_record(store.fd, "index.json")
    return None


def finish_publication(store, *, recovering=False):
    # Only the exact proposed index may be rolled back. An unrelated index,
    # lost attachment or failed rollback must keep the journal for inspection.
    record = read_json(store.fd, PUBLICATION)
    idle = dict(owner=f"{PROJECT}/{store.folder.name}/publish-v1")
    if record == idle:
        require(recovering, "登记记录丢失")
        return
    require(record["owner"] == idle["owner"] and ID.fullmatch(record["id"])
            and record["parent"] == os.fstat(store.fd).st_ino, "登记记录归属异常")
    before = record["before"].encode() if record["before"] is not None else None
    rollback = before if before is not None else index_bytes(store, [])
    require(hashlib.sha256(rollback).hexdigest() == record["old_hash"], "登记备份损坏")
    parse_index(store.folder, json.loads(rollback))
    actual = current_index(store)
    if actual in (before, rollback):
        require(recovering, "新索引未提交")
    else:
        require(actual and hashlib.sha256(actual).hexdigest() == record["new_hash"],
                "未完成的登记与当前索引不符，请人工核查")
        rows = parse_index(store.folder, json.loads(actual))
        require(rows and rows[0]["id"] == record["id"], "登记 ID 不符")

        def unchanged():
            require(current_index(store) == actual, "索引已变化，停止登记或回滚")

        def finalize(validate):
            def commit():
                # The idle rename is the commit point. Retain the rollback data
                # through fsync and the last check of the full directory tree.
                validate()
                unchanged()
                require(read_json(store.fd, PUBLICATION) == record, "登记记录已变化，停止提交")

            atomic_json(store, store.fd, PUBLICATION, idle, commit)
            unchanged()

        try:
            check_published(store, rows[0], finalize)
            return
        except (ValueError, OSError):
            store.check()
            unchanged()
            # Best effort if a writer changed the package after the commit
            # point. Pre-commit failures still have the original journal.
            saved = read_json(store.fd, PUBLICATION)
            require(saved in (idle, record), "登记记录已变化，停止回滚")
            if saved == idle:
                atomic_json(store, store.fd, PUBLICATION, record, unchanged)
            atomic_json(store, store.fd, "index.json", rollback, unchanged)
            if not recovering:
                raise
    atomic_json(store, store.fd, PUBLICATION, idle)


def rotate(store, rows, keep, active):
    # No path check can make unlink conditional on the ancestry staying put.
    # Retire in the index only. Do not rename, claim, or remove expired data.
    builds = [r for r in rows if not r.get("cleanup")]
    candidates = [r for r in builds[keep:] if not r["held"] and "inode" in r
                  and not host_reserves(active, store.folder.name, r["id"])]
    for row in candidates:
        try:
            review_expired(store, row)
        except (ValueError, OSError):
            store.check()
            row["cleanup"] = "blocked"
        else:
            row["cleanup"] = "deferred"
    before = store.index
    require(current_index(store) == before, "登记前旧索引发生变化")
    journal = dict(owner=f"{PROJECT}/{store.folder.name}/publish-v1", id=rows[0]["id"],
                   parent=os.fstat(store.fd).st_ino,
                   before=before.decode() if before is not None else None,
                   old_hash=hashlib.sha256(before or index_bytes(store, [])).hexdigest(),
                   new_hash=hashlib.sha256(index_bytes(store, rows)).hexdigest())
    atomic_json(store, store.fd, PUBLICATION, journal)

    save(store, rows, lambda: check_published(store, rows[0]))
    store.check()
    finish_publication(store)
    return [r["id"] for r in candidates]


def retry_cleanup(folder, key):
    require(ID.fullmatch(key), "非法 Build ID")
    with install_state(folder) as (store, active):
        require(not host_reserves(active, folder.name, key), "已有安装占用")
        rows = read_index(folder, store.fd)
        row = next((r for r in rows if r["id"] == key and r.get("cleanup")), None)
        require(row and not row["held"] and "inode" in row, "只可复查身份已登记的清理任务")
        if not exists_at(store.fd, key) and ("quarantine" not in row or
                not exists_at(store.fd, ".cleanup-" + row["quarantine"])):
            rows.remove(row)
            save(store, rows)
            return dict(id=key, cleanup="already-absent")
        try:
            review_expired(store, row)
        except (ValueError, OSError) as exc:
            store.check()
            row["cleanup"] = "blocked"
            save(store, rows)
            raise ValueError(f"需人工核查，未删除文件：{exc}") from exc
        row["cleanup"] = "deferred"
        save(store, rows)
        return dict(id=key, cleanup="deferred", removed=False)


@contextmanager
def install_state(folder):
    # Pin the target before waiting for either lock. Keep the order host -> target.
    with Storage() as store:
        store.folder = folder
        store.fd = store.pin(folder)
        store.host = store.pin(Path(git("rev-parse", "--git-common-dir")))
        store.lock(store.host, "xiaomu-install.lock")
        store.lock(store.fd, ".index.lock")
        if exists_at(store.fd, PUBLICATION):
            finish_publication(store, recovering=True)
        store.index = current_index(store)
        active = None
        if exists_at(store.host, RESERVATION):
            active = read_json(store.host, RESERVATION)
            require(isinstance(active, dict) and active["target"] in TARGETS
                    and ID.fullmatch(active["id"])
                    and ("hold" not in active or HASH.fullmatch(active["hold"]))
                    and ("session" not in active or ("hold" in active and ID.fullmatch(active["session"]))),
                    "安装占用记录损坏")
        yield store, active
        store.check()


def host_reserves(active, target, key, ref=None):
    # A legacy reservation without a holder protects the entire build.
    return (active is not None and active["target"] == target and active["id"] == key
            and (ref is None or "hold" not in active or active["hold"] == ref))


def status(folder, token=None):
    with install_state(folder) as (store, active):
        rows = read_index(folder, store.fd)
        if token is not None:
            ref = token_hash(token)
            ids = [r["id"] for r in rows if ref in r["holds"]]
            require(len(ids) <= 1, "凭据对应多份构建，需人工核查")
            return dict(target=folder.name, held=bool(ids), id=ids[0] if ids else None)
        host = None
        if active:
            host = dict(target=active["target"], id=active["id"], session=active.get("session"))
            if active["target"] == folder.name:
                host["matched"] = "session" in active and any(
                    r["id"] == active["id"] and r.get("installing") == active["hold"]
                    and r.get("session") == active["session"] for r in rows)
        known = {r["id"] for r in rows}
        names = sorted(os.listdir(store.fd))
        work = native_parent(store, folder)
        in_progress = sorted(os.listdir(work)) if work is not None else []
        builds = []
        for row in rows:
            reserved = host_reserves(active, folder.name, row["id"])
            builds.append(dict(id=row["id"], state=row.get("cleanup", "success"),
                               identity_recorded="inode" in row,
                               quarantine=".cleanup-" + row["quarantine"] if "quarantine" in row else None,
                               present=row["id"] in names, held=row["held"],
                               legacy=row["legacy"], hold_count=len(row["holds"]),
                               installing="installing" in row or reserved,
                               session=row.get("session", active.get("session") if reserved else None)))
        # Names only. An unregistered directory may still be in active use.
        live = [r["id"] for r in rows if not r.get("cleanup")] + [None, None]
        return dict(target=folder.name, directory=str(folder), host_install=host,
                    latest=live[0], previous=live[1],
                    native_pending=[n for n in in_progress if n.startswith(".pending-") and ID.fullmatch(n[9:])],
                    pending=[n for n in names if n.startswith(".pending-") and ID.fullmatch(n[9:])],
                    unindexed=[n for n in names if ID.fullmatch(n) and n not in known],
                    quarantines=[n for n in names if n.startswith(".cleanup-") and ID.fullmatch(n[9:])],
                    builds=builds)


def token_hash(token):
    require(isinstance(token, str) and HASH.fullmatch(token), "需要本次保留的 hold_token")
    return hashlib.sha256(token.encode()).hexdigest()


def result(folder, info, token, *, issue=False):
    response = dict(**info, held=bool(token),
                    installation="self-sign-required" if folder.name == DEVICE else
                    ("hold-first" if not token else "adb" if folder.name == ANDROID else "simulator"),
                    paths=[str(folder / info["id"] / a["path"]) for a in info["artifacts"]])
    if issue or not token:
        response["hold_token"] = token
    return response


def commit_directory(store, source, dest, original, verify, *, receipt=None):
    # Waiting for a lock and renaming a directory are both substitution points.
    def check(name):
        with directory_at(store.fd, name) as fd:
            require(os.path.samestat(original, os.fstat(fd)), "暂存或交付目录已替换")
            entries, recheck = scan_tree(fd, allow_finder=receipt is None)
            verify(entries)
            attached(store.fd, name, fd)
            store.check()
            if receipt and name == dest:
                receipt(recheck)
                recheck()
                attached(store.fd, name, fd)
                store.check()

    check(source)
    require(not exists_at(store.fd, dest), "交付目录已存在，禁止覆盖")
    os.rename(source, dest, src_dir_fd=store.fd, dst_dir_fd=store.fd)
    check(dest)


def publish(folder, version, keep, held, root=None, token=None, *, release=None):
    require(token is None or held, "凭据只能用于保留构建")
    require(release is None or (folder.name == ANDROID and held and token), "CI 验收必须预置 Android 保留凭据")
    issue = token is None
    key = uuid.uuid4().hex
    stage = folder / (".pending-" + key)
    native = folder.parent / ".native" / folder.name / stage.name
    try:
        with Storage() as output:
            output.folder = folder
            parent = output.pin(folder)
            work = native_parent(output, folder, create=True)
            output.check()
            require(os.fstat(work).st_dev == os.fstat(parent).st_dev, "原生工作目录跨卷")
            os.mkdir(native.name, 0o700, dir_fd=work)
            fd = output.stage = output.enter_context(directory_at(work, native.name))
            output.links.append((work, native.name, fd))
            original = os.fstat(fd)
            with workspace_lock() as lock:
                info = dict(id=key, project=PROJECT, version=version, type="test",
                            branch=git("branch", "--show-current") or "DETACHED",
                            commit=git("rev-parse", "HEAD"), dirty=bool(git("status", "--porcelain")),
                            worktree=hashlib.sha256(os.fsencode(Path.cwd())).hexdigest()[:16],
                            target=folder.name, platform=folder.name.split("-")[0],
                            arch="arm64")
                output.check()
                if release is None:
                    info["artifacts"] = build(native, folder.name, version, lock, root, output)
                else:
                    apk, ci = release
                    info.update(type="ci-release", ci=ci)
                    info["artifacts"] = stage_release(native, version, output, apk, ci["apk_sha256"])
                output.check()
                if folder.name == SIM:
                    info["arch"] = simulator_arch(native / folder.name / "Xiaomu.app")
            info["time"] = datetime.datetime.now(datetime.timezone.utc).isoformat()
            metadata = json.dumps(info, indent=2).encode()
            output.check()
            write_new(fd, "build-info.json", metadata)
            output.check()
            entries = inventory(fd)
            require(entries["build-info.json"][3] == hashlib.sha256(metadata).hexdigest(),
                    "构建记录已变化")
            check_layout(entries, folder.name, version)
            require(entries["SHA256SUMS"][3] == hashlib.sha256(checksums(entries)).hexdigest(),
                    "测试构建 SHA256SUMS 已变化")
            require(info["artifacts"] == [artifact(entries, folder.name, version)], "校验后安装包发生变化")
            if held and token is None:
                token = secrets.token_hex(32)
            row = dict(id=key, held=held, holds=[token_hash(token)] if held else [],
                       legacy=False, inode=os.fstat(fd).st_ino, snapshot=snapshot(entries))

            def verify(current):
                require(snapshot(current) == row["snapshot"], "登记前构建内容已变化")

            # Transfer the verified tree as a unit, preserving modes and inodes.
            output.check()
            require(not exists_at(parent, stage.name), "暂存目录冲突")
            os.rename(native.name, stage.name, src_dir_fd=work, dst_dir_fd=parent)
            output.links[-1] = (parent, stage.name, fd)
            output.check()
            with install_state(folder) as (store, active):
                output.check()
                require(os.path.samestat(os.fstat(parent), os.fstat(store.fd)), "构建父目录已变化")
                rows = read_index(folder, store.fd)
                if held:
                    require(not any(row["holds"][0] in r["holds"] for r in rows),
                            "凭据已使用，请核查对应保留")
                commit_directory(store, stage.name, key, original, verify)
                pending = rotate(store, [row, *rows], keep, active)
                require(os.path.samestat(original, os.stat(key, dir_fd=store.fd, follow_symlinks=False)),
                        "已登记的目录发生变化，核查索引")
            return dict(result(folder, info, token, issue=issue), cleanup_pending=pending)
    except BaseException:
        print("构建未正常完成，请按 ID 核查原生输出、暂存及索引", key, file=sys.stderr)
        raise


def find_build(rows, key):
    row = next((r for r in rows if r["id"] == key and not r.get("cleanup")), None)
    require(row, "该构建不在成功记录中")
    return row


def verified_info(folder, row):
    key = row["id"]
    fd = open_directory(folder / key)
    try:
        root = os.fstat(fd)
        require(root.st_dev == folder.stat().st_dev
                and ("inode" not in row or row["inode"] == root.st_ino),
                "构建目录已替换或跨卷")
        entries = inventory(fd)
        require(snapshot(entries) == row["snapshot"], "构建内容已变化")
        metadata = read_record(fd, "build-info.json")
        require(hashlib.sha256(metadata).hexdigest() == entries["build-info.json"][3], "读取时构建记录发生变化")
        info = json.loads(metadata)
        require(info["id"] == key and info["target"] == folder.name and info["project"] == PROJECT
                and (info["type"] == "test" or (info["type"] == "ci-release" and folder.name == ANDROID)),
                "构建目标不符")
        require(info["artifacts"] == [artifact(entries, folder.name, info["version"])], "安装包校验失败")
        return info
    finally:
        os.close(fd)


def change_hold(folder, key, held, token=None):
    require(ID.fullmatch(key), "非法 Build ID")
    with install_state(folder) as (store, active):
        rows = read_index(folder, store.fd)
        row = find_build(rows, key)
        if held:
            issue = token is None
            if issue:
                token = secrets.token_hex(32)
            ref = token_hash(token)
            require(not any(ref in r["holds"] for r in rows), "凭据已使用，请核查对应保留")
            info = verified_info(folder, row)
            row["holds"].append(ref)
            row["held"] = True
            save(store, rows)
            return result(folder, info, token, issue=issue)
        ref = token_hash(token)
        require(ref != row.get("installing") and not host_reserves(active, folder.name, key, ref),
                "安装未结束，不可解除该保留")
        if ref not in row["holds"]:
            return dict(id=key, released=False, held=row["held"])
        verified_info(folder, row)
        row["holds"].remove(ref)
        row["held"] = bool(row["holds"] or row["legacy"])
        save(store, rows)
        return dict(id=key, released=True, held=row["held"])


def remove_reservation(store):
    store.check()
    try:
        os.unlink(RESERVATION, dir_fd=store.host)
    except OSError as exc:
        raise OSError(f"主机安装占用清除失败，请保留凭据并用 --status 核对本轮会话：{exc}") from exc


def installation(folder, key, action, token, session=None):
    require(ID.fullmatch(key) and action in ("begin", "end"), "非法安装操作")
    ref = token_hash(token)
    with install_state(folder) as (store, active):
        rows = read_index(folder, store.fd)
        row = find_build(rows, key)
        require(ref in row["holds"], "请使用自己的有效保留")
        if action == "end":
            require(session and ID.fullmatch(session) and active == dict(
                target=folder.name, id=key, hold=ref, session=session), "安装会话不匹配")
            if "installing" in row:
                require(row["installing"] == ref and row.get("session") == session, "索引会话不匹配")
                del row["installing"], row["session"]
                save(store, rows)
            # A host-only entry can remain after interrupted begin or end.
            # Only the matching session and hold may complete its recovery.
            remove_reservation(store)
            return dict(target=folder.name, id=key, installation="ended", held=True)
        require(active is None and "installing" not in row, "已有安装占用，请先确认其已结束")
        require("inode" in row, "旧构建缺少根目录身份，请重新构建")
        require(folder.name != DEVICE, "未签名 IPA 需先自行签名，不能直接安装")
        info = verified_info(folder, row)
        session = uuid.uuid4().hex
        owner = dict(target=folder.name, id=key, hold=ref, session=session)
        atomic_json(store, store.host, RESERVATION, owner)
        row.update(installing=ref, session=session)
        try:
            save(store, rows)
        except (OSError, ValueError):
            # Fail closed on ambiguity. A host-only reservation is visible via
            # --status and remains protected if the rollback itself fails.
            persisted = find_build(read_index(folder, store.fd), key)
            if "installing" not in persisted and read_json(store.host, RESERVATION) == owner:
                remove_reservation(store)
            raise
        response = result(folder, info, token)
        response.update(installation="reserved-manual", session=session)
        return response


def device_action(folder, key, action, token, session, serial):
    from android_install import InstallPending, install

    # Protect live automatic sessions even against a premature matching end.
    common = Path(git("rev-parse", "--git-common-dir"))
    with locked(common / "xiaomu-adb.lock", timeout=0):
        if action != "install":
            return installation(folder, key, action, token, session)
        require(folder.name == ANDROID, "仅支持 Android 真机，未签名 IPA 需要自签")
        booking = installation(folder, key, "begin", token)
        try:
            result = install(booking, serial, file_hash)
        except InstallPending:
            # A vendor confirmation dialog can outlive the adb subprocess.
            raise
        except (ValueError, OSError, subprocess.SubprocessError, zipfile.BadZipFile):
            # Keep the hold on both success and failure.
            installation(folder, key, "end", token, booking["session"])
            raise
        installation(folder, key, "end", token, booking["session"])
        return result


def release_files(version):
    for target in (ANDROID, DEVICE):
        yield target, installers(target, version)[0]


def github_api(path):
    proc = subprocess.run(["gh", "api", "--hostname", "github.com", f"repos/{GITHUB_REPO}/{path}"],
                          env=dict(os.environ, GH_PROMPT_DISABLED="1"), capture_output=True, timeout=180)
    require(proc.returncode == 0, "读取 GitHub Actions 失败，请核对 gh 授权、运行与附件 ID")
    return proc.stdout


def fetch_release(version, run_id, commit, artifact_id, *, pr=None):
    # Never infer the build from a tag, latest run, local checkout or directory.
    require(re.fullmatch(r"[1-9][0-9]*", run_id) and re.fullmatch(r"[0-9a-f]{40}", commit)
            and re.fullmatch(r"[1-9][0-9]*", artifact_id), "需要运行 ID、完整提交 SHA 和组合附件 ID")
    require(pr is None or re.fullmatch(r"[1-9][0-9]*", pr), "需要有效 PR 编号")
    run = json.loads(github_api(f"actions/runs/{run_id}"))
    attempt = run["run_attempt"]
    require(run["id"] == int(run_id) and run["head_sha"] == commit
            and run["head_repository"]["full_name"] == GITHUB_REPO
            and run["path"] == ".github/workflows/build.yml" and run["event"] in ("push", "workflow_dispatch")
            and run["status"] == "completed" and run["conclusion"] == "success"
            and type(attempt) is int and attempt > 0, "需要指定提交成功完成的移动构建")
    source = {}
    if pr is None:
        require(run["head_branch"] == "main", "默认仅允许 main 移动构建")
    else:
        require(run["event"] == "workflow_dispatch" and run["head_branch"] not in (None, "", "main"),
                "PR 验收仅允许手动触发的分支构建")
        pull = json.loads(github_api(f"pulls/{pr}"))
        head, base = pull["head"], pull["base"]
        require(pull["number"] == int(pr) and pull["state"] == "open" and pull["draft"] is False
                and head["repo"]["full_name"] == base["repo"]["full_name"] == GITHUB_REPO
                and base["ref"] == "main" and head["ref"] == run["head_branch"] and head["sha"] == commit,
                "构建不对应本仓库指定 PR 的当前分支和提交")
        source = dict(pr=int(pr), branch=head["ref"])
    path = f"actions/artifacts/{artifact_id}"
    asset = json.loads(github_api(path))
    require(asset["id"] == int(artifact_id) and asset["expired"] is False
            and asset["workflow_run"]["id"] == int(run_id) and asset["workflow_run"]["head_sha"] == commit
            and asset["name"] == f"xiaomu-release-{commit}-{attempt}", "组合附件与运行、提交或最新尝试不符")
    # gh and the APK/IPA readers keep their input in memory. Reject oversized
    # artifacts before downloading or expanding any ZIP member.
    limit = 512 * 1024 * 1024
    require(0 < asset["size_in_bytes"] <= limit, "CI 组合附件大小异常")
    blob = github_api(path + "/zip")
    require(len(blob) == asset["size_in_bytes"] and "sha256:" + hashlib.sha256(blob).hexdigest() == asset["digest"],
            "GitHub 组合附件摘要不符")
    names = [name for _, name in release_files(version)]
    with zipfile.ZipFile(io.BytesIO(blob)) as z:
        require(sorted(z.namelist()) == sorted([*names, "SHA256SUMS"]), "需要完整且仅含三件套的 CI 组合附件")
        require(sum(entry.file_size for entry in z.infolist()) <= limit, "CI 组合附件解压体积异常")
        apk, ipa = (z.read(name) for name in names)
        sums = z.read("SHA256SUMS")
    hashes = [hashlib.sha256(data).hexdigest() for data in (apk, ipa)]
    require(sums == "".join(f"{sha}  {name}\n" for sha, name in zip(hashes, names)).encode(),
            "CI 组合 SHA256SUMS 不符")
    inspect_ipa(io.BytesIO(ipa), version)
    return apk, dict(run_id=int(run_id), attempt=attempt, commit=commit, artifact_id=int(artifact_id),
                     digest=asset["digest"], apk_sha256=hashes[0], ipa_sha256=hashes[1], **source)


def stage_release(stage, version, store, apk, expected):
    name = installers(ANDROID, version)[0]
    os.mkdir(ANDROID, 0o700, dir_fd=store.stage)
    with directory_at(store.stage, ANDROID) as child:
        write_new(child, name, apk)
        attached(store.stage, ANDROID, child)
    store.check()
    signer = inspect_apk(stage / ANDROID / name, version, debug=False)
    require(signer == RELEASE_CERT_SHA256, "CI APK 与历史发布证书不符")
    entries = inventory(store.stage)
    item = artifact(entries, ANDROID, version)
    require(set(payload(entries)) == {ANDROID, item["path"]} and item["sha256"] == expected,
            "CI 验收包内容已变化")
    write_new(store.stage, "SHA256SUMS", checksums(entries))
    return [item]


def archive(base, source, version):
    require(stat.S_ISDIR(source.lstat().st_mode), "正式来源目录异常")
    source = source.resolve(strict=True)
    names = [name for _, name in release_files(version)]
    require(set(os.listdir(source)) == {*names, "SHA256SUMS"}, "需要完整且仅含三件套的同次发布目录")
    sums = source / "SHA256SUMS"
    for path in source.iterdir():
        mode = path.lstat()
        require(stat.S_ISREG(mode.st_mode) and mode.st_nlink == 1, "正式附件必须为独立普通文件")
    expected = {name: file_hash(source / name) for name in names}
    manifest = sums.read_bytes()
    require(manifest == "".join(f"{sha}  {name}\n" for name, sha in expected.items()).encode(),
            "正式组合 SHA256SUMS 不符")
    checksum = hashlib.sha256(manifest).hexdigest()
    dest = base / version
    layout = {target + "/" + name: expected[name] for target, name in release_files(version)}
    layout["SHA256SUMS"] = checksum

    def verify(entries):
        require(set(entries) == {*layout, ANDROID, DEVICE}
                and all(len(entries[name]) == 4 and entries[name][3] == sha
                        for name, sha in layout.items()), "归档交付内容与原始附件不符")

    with Storage() as store:
        store.fd = store.pin(base)
        source_fd = store.pin(source)
        store.lock(store.fd, ".archive.lock")
        receipt = f".verified-{version}.json"
        require(not exists_at(store.fd, version) and not exists_at(store.fd, receipt),
                "版本归档已存在，禁止覆盖")
        stage = base / (".pending-" + uuid.uuid4().hex)
        os.mkdir(stage.name, 0o700, dir_fd=store.fd)
        try:
            with directory_at(store.fd, stage.name) as parent:
                original = os.fstat(parent)

                def copy(name, dst):
                    store.check()
                    attached(store.fd, stage.name, parent)
                    src = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=source_fd)
                    with os.fdopen(src, "rb") as f:
                        mode = os.fstat(src)
                        require(stat.S_ISREG(mode.st_mode) and mode.st_nlink == 1, "正式附件路径异常")
                        out = os.open(name, os.O_WRONLY | os.O_EXCL | os.O_CREAT | os.O_NOFOLLOW,
                                      0o600, dir_fd=dst)
                        with os.fdopen(out, "wb") as g:
                            shutil.copyfileobj(f, g)
                        attached(source_fd, name, src)

                for target, name in release_files(version):
                    os.mkdir(target, 0o700, dir_fd=parent)
                    with directory_at(parent, target) as child:
                        copy(name, child)
                copy(sums.name, parent)
                verify(inventory(parent, allow_finder=False))
            inspect_apk(stage / ANDROID / names[0], version, debug=False)
            inspect_ipa(stage / DEVICE / names[1], version, native=True)
            # A directory may remain after a failed final check. Keep its
            # original expected hashes outside the release file set.
            def record_verified(recheck):
                record = dict(project=PROJECT, version=version, inode=original.st_ino, files=layout)
                write_new(store.fd, receipt, json.dumps(record).encode(), before_write=recheck)

            commit_directory(store, stage.name, version, original, verify, receipt=record_verified)
        except BaseException:
            print("归档未完成，禁止交付，核查", stage, dest, file=sys.stderr)
            raise
    return dict(type="archive", version=version, path=str(dest), sha256=checksum, receipt=str(base / receipt))


def main():
    parser = argparse.ArgumentParser(allow_abbrev=False)
    parser.add_argument("target", choices=TARGETS, nargs="?")
    opts = parser.add_mutually_exclusive_group()
    opts.add_argument("--hold", action="store_true")
    opts.add_argument("--status", action="store_true")
    opts.add_argument("--retry-cleanup", metavar="ID")
    opts.add_argument("--pin", metavar="ID")
    opts.add_argument("--unpin", metavar="ID")
    opts.add_argument("--install", metavar="ID")
    parser.add_argument("--ci-release", nargs=3, metavar=("RUN_ID", "COMMIT", "ARTIFACT_ID"),
                        help="从指定的 GitHub 组合附件保留发布 APK，仅供同签名覆盖验收")
    parser.add_argument("--ci-pr", metavar="NUMBER", help="仅验收本仓库指定 PR 当前提交的手动构建")
    parser.add_argument("--device", metavar="SERIAL")
    opts.add_argument("--begin-install", metavar="ID")
    opts.add_argument("--end-install", metavar="ID")
    opts.add_argument("--archive", type=Path, metavar="VERIFIED_RELEASE_DIR")
    parser.add_argument("--token-stdin", action="store_true",
                        help="通过标准输入预置本次 --hold 或 --pin 的凭据，或配合 --status 查询")
    parser.add_argument("--session", metavar="SESSION_ID", help="结束安装时传入本轮会话 ID")
    args = parser.parse_args()
    require(args.ci_pr is None or args.ci_release, "--ci-pr 必须配合 --ci-release")
    require(not args.ci_release or (args.target == ANDROID and args.hold and args.token_stdin),
            "--ci-release 只允许 android-arm64 --hold --token-stdin")
    token = None
    if args.token_stdin:
        require(args.hold or args.pin is not None or args.status,
                "--token-stdin 仅配合 --hold、--pin 或 --status 使用")
        require(not sys.stdin.isatty(), "请通过标准输入传入自己的 hold_token")
        token = sys.stdin.readline(66).strip()
        token_hash(token)
    require(args.device is None or args.install is not None, "--device 只适用于 --install")
    require((args.session is not None) == (args.end_install is not None),
            "--end-install 必须同时指定 --session")
    require(bool(args.target) != bool(args.archive), "指定单个测试目标或 --archive 目录")
    manifest = json.loads(Path("mygo.json").read_bytes())
    version = manifest["version"]
    require(re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", version), "非预期版本号")
    root, keep = config(Path.home() / ".config/xiaomu/build.env")
    base = storage(root, manifest.get("out") or "dist", bool(args.archive))
    if args.archive:
        return archive(base, args.archive, version)
    folder = mkdirs(base, args.target)
    if args.status:
        return status(folder, token)
    if args.retry_cleanup is not None:
        return retry_cleanup(folder, args.retry_cleanup)
    if args.pin is not None:
        return change_hold(folder, args.pin, True, token)
    for action, key in (("install", args.install), ("begin", args.begin_install), ("end", args.end_install),
                        ("unpin", args.unpin)):
        if key is not None:
            require(not sys.stdin.isatty(), "请通过标准输入传入自己的 hold_token")
            token = sys.stdin.readline(66).strip()
            if action == "unpin":
                return change_hold(folder, key, False, token)
            return device_action(folder, key, action, token, args.session, args.device)
    require("updates" not in manifest and not manifest.get("android", {}).get("keystore")
            and manifest["ios"]["distribution"] == "unsigned" and manifest["identifier"] == APP,
            "需要项目默认标识、Android 测试签名及 iOS unsigned 配置")
    release = fetch_release(version, *args.ci_release, pr=args.ci_pr) if args.ci_release else None
    return publish(folder, version, keep, args.hold, root, token, release=release)


if __name__ == "__main__":
    try:
        print(json.dumps(main()))
    except (OSError, ValueError, StorageChanged, KeyError, TypeError, zipfile.BadZipFile, subprocess.SubprocessError) as error:
        sys.exit(f"本地构建停止：{error}")
