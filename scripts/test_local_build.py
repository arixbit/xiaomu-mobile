"""Offline fixtures only. Run from the repository root."""
from concurrent.futures import ThreadPoolExecutor
from contextlib import nullcontext
import fcntl
import hashlib
import io
import json
import os
from pathlib import Path
import plistlib
import shutil
import subprocess
import tempfile
import threading
import unittest
from unittest.mock import patch
import uuid

import local_build as b
import android_install as ai
import mobile_package as mp
import zipfile


VERSION = "1.2.3"
real_build = b.build


def fake_build(stage, target, version, lock, root, store):
    folder = stage / target
    folder.mkdir()
    artifact = folder / b.installers(target, version)[0]
    artifact.write_bytes(stage.name.encode())
    (stage / "SHA256SUMS").write_text(f"{b.file_hash(artifact)}  {target}/{artifact.name}\n")
    return [dict(name=artifact.name, path=f"{target}/{artifact.name}",
                 size=artifact.stat().st_size, sha256=b.file_hash(artifact))]


class LocalBuild(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        self.folder = b.mkdirs(self.root, "Builds", b.PROJECT, "android-arm64")
        def fake_git(*args):
            return str(self.root) if "--git-common-dir" in args else "fixture"

        for key, value in (("build", fake_build), ("git", fake_git),
                           ("workspace_lock", nullcontext)):
            mock = patch.object(b, key, value)
            mock.start()
            self.addCleanup(mock.stop)

    def run_build(self, held=False):
        return b.publish(self.folder, VERSION, 2, held)

    def assert_deferred(self, build):
        key = build["id"]
        row = next(r for r in b.status(self.folder)["builds"] if r["id"] == key)
        self.assertEqual(row["state"], "deferred")
        self.assertEqual(b.file_hash(Path(build["paths"][0])), build["artifacts"][0]["sha256"])
        with self.assertRaises(ValueError):
            b.change_hold(self.folder, key, True)

    def test_config(self):
        env = self.root / "build.env"
        self.assertEqual(b.config(env), (None, 2))
        with patch.object(Path, "cwd", return_value=self.root):
            self.assertEqual(b.storage(None, "build"), self.root / "build/tests")
        env.write_text("# OK\nXIAOMU_STORAGE_ROOT=/Volumes/Example Disk\nXIAOMU_TEST_KEEP=3")
        self.assertEqual(b.config(env), (Path("/Volumes/Example Disk"), 3))
        for value in ("", "/Volumes/..", "/Volumes/foo/link", "/Volumes/../other",
                      "/", "$(touch bad)", "/Volumes/x\nXIAOMU_TEST_KEEP=0",
                      "/Volumes/x\nXIAOMU_STORAGE_ROOT=/Volumes/y"):
            env.write_text("XIAOMU_STORAGE_ROOT=" + value)
            with self.assertRaises(ValueError):
                b.config(env)

    def test_volume(self):
        missing = self.root / "missing"
        with self.assertRaises((ValueError, OSError)):
            b.volume(missing, self.root)
        self.assertFalse(missing.exists())
        info = dict(MountPoint=str(self.root), VolumeName=self.root.name,
                    FilesystemType="apfs", Internal=False, WritableVolume=True,
                    VolumeUUID=str(uuid.uuid4()))
        with patch.object(b.sys, "platform", "darwin"), patch("os.path.ismount", return_value=True), \
                patch("subprocess.check_output", side_effect=lambda *a, **kw: plistlib.dumps(info)):
            b.volume(self.root, self.root)
            for key, value in (("WritableVolume", False), ("Internal", True),
                               ("VolumeUUID", str(uuid.uuid4())), ("VolumeName", "wrong")):
                with patch.dict(info, {key: value}), self.assertRaises(ValueError):
                    b.volume(self.root, self.root)

    def test_retention_failure_and_isolation(self):
        other = [self.root / "Releases", self.root / "Builds/other",
                 self.folder.parent / "ios-simulator", self.folder.parent / "ios-arm64"]
        for d in other:
            d.mkdir()
            (d / "manual.apk").write_bytes(b"keep")
        first, second, third = [self.run_build() for _ in range(3)]
        self.assert_deferred(first)
        before = (self.folder / "index.json").read_bytes()
        data = json.loads(before)
        self.assertEqual([data["latest"], data["previous"]], [third["id"], second["id"]])
        with patch.object(b, "build", side_effect=ValueError), self.assertRaises(ValueError):
            self.run_build()
        self.assertEqual(before, (self.folder / "index.json").read_bytes())
        for x in (second, third):
            self.assertEqual(b.file_hash(Path(x["paths"][0])), x["artifacts"][0]["sha256"])
        for d in other:
            self.assertEqual((d / "manual.apk").read_bytes(), b"keep")

    def test_hold_install_and_unlock(self):
        held = self.run_build(True)
        for _ in range(3):
            self.run_build()
        result = b.change_hold(self.folder, held["id"], True)
        self.assertEqual(result["paths"], held["paths"])
        self.assertEqual(Path(result["paths"][0]).read_text(), ".pending-" + held["id"])
        self.assertEqual(result["installation"], "adb")
        b.change_hold(self.folder, held["id"], False, held["hold_token"])
        self.assertTrue(Path(result["paths"][0]).exists())
        b.change_hold(self.folder, held["id"], False, result["hold_token"])
        self.run_build()
        self.assert_deferred(result)

    def test_install_reservation(self):
        self.folder = b.mkdirs(self.folder.parent, "android-arm64")
        first, second = self.run_build(True), self.run_build(True)
        sessions = {}

        def reserve(x, action):
            if action == "unpin":
                return b.change_hold(self.folder, x["id"], False, x["hold_token"])
            result = b.installation(self.folder, x["id"], action, x["hold_token"],
                                    sessions.get(x["id"]) if action == "end" else None)
            if action == "begin":
                sessions[x["id"]] = result["session"]
            return result
        self.assertEqual(reserve(first, "begin")["paths"], first["paths"])
        for x, action in ((second, "begin"), (first, "unpin"), (second, "end")):
            with self.assertRaises(ValueError):
                reserve(x, action)
        reserve(first, "end")
        self.assertTrue(reserve(second, "begin")["held"])
        reserve(second, "end")
        self.assertFalse(reserve(second, "unpin")["held"])

    def test_concurrent_commit_and_cleanup(self):
        pending = self.folder / ".pending-manual"
        pending.mkdir()
        with ThreadPoolExecutor(max_workers=4) as pool:
            results = list(pool.map(lambda _: self.run_build(), range(8)))
        ids = {r["id"] for r in results}
        self.assertEqual(len(ids), 8)
        live = {r["id"] for r in b.read_index(self.folder) if not r.get("cleanup")}
        self.assertEqual(len(live), 2)
        self.assertEqual(ids, {i for i in ids if (self.folder / i).exists()})
        self.assertEqual(live, {b.status(self.folder)[k] for k in ("latest", "previous")})
        self.assertTrue(pending.exists())

    def test_locked_publication_rechecks_the_entire_build(self):
        for case in ("same-mtime", "metadata", "link", "extra", "finder"):
            with self.subTest(case=case):
                first, second = self.run_build(), self.run_build()
                before = (self.folder / "index.json").read_bytes()
                ready = threading.Event()
                flock = fcntl.flock
                lock = self.folder / ".index.lock"

                def probe(fd, op):
                    try:
                        return flock(fd, op)
                    except BlockingIOError:
                        if os.path.samestat(os.fstat(fd), lock.stat()):
                            ready.set()
                        raise

                with ThreadPoolExecutor(1) as pool, patch.object(fcntl, "flock", probe):
                    with b.locked(lock):
                        future = pool.submit(self.run_build)
                        self.assertTrue(ready.wait(5))
                        stage, = self.folder.glob(".pending-*")
                        if case == "same-mtime":
                            path = stage / first["artifacts"][0]["path"]
                            old = path.stat()
                            path.write_bytes(b"x" * old.st_size)
                            os.utime(path, ns=(old.st_atime_ns, old.st_mtime_ns))
                        elif case == "metadata":
                            (stage / "build-info.json").write_text("{}")
                        elif case == "link":
                            (stage / "link").symlink_to(self.root)
                        else:
                            (stage / (".DS_Store" if case == "finder" else ".extra")).touch()
                    if case == "finder":
                        result = future.result()
                        self.assertEqual(b.status(self.folder)["latest"], result["id"])
                    else:
                        with self.assertRaises(ValueError):
                            future.result()
                        self.assertEqual(before, (self.folder / "index.json").read_bytes())
                        for old in (first, second):
                            self.assertEqual(b.file_hash(Path(old["paths"][0])), old["artifacts"][0]["sha256"])
                        self.assertIn(stage.name, b.status(self.folder)["pending"])
                        stage.rename(self.root / case)

    def test_swap_at_publication_rename_does_not_rotate(self):
        first = self.run_build()
        self.run_build()
        before = (self.folder / "index.json").read_bytes()
        rename = os.rename
        for when in ("before", "after"):
            def swap(src, dst, **kw):
                if src == dst:
                    return rename(src, dst, **kw)
                if when == "before":
                    rename(src, self.root / when, src_dir_fd=kw["src_dir_fd"])
                    os.mkdir(src, dir_fd=kw["src_dir_fd"])
                rename(src, dst, **kw)
                if when == "after":
                    rename(dst, self.root / when, src_dir_fd=kw["dst_dir_fd"])
                    os.mkdir(dst, dir_fd=kw["dst_dir_fd"])

            with patch.object(os, "rename", swap), self.assertRaises(ValueError):
                self.run_build()
            self.assertEqual(before, (self.folder / "index.json").read_bytes())
            self.assertTrue(Path(first["paths"][0]).is_file())
        self.assertEqual(len(b.status(self.folder)["unindexed"]), 2)

    def test_artifact_changed_during_index_fsync_does_not_rotate(self):
        first, second = self.run_build(), self.run_build()
        before = (self.folder / "index.json").read_bytes()
        fsync = os.fsync

        def change(fd):
            fsync(fd)
            if not any(self.folder.glob(".index.json-*")):
                return
            new, = (p for p in self.folder.iterdir() if b.ID.fullmatch(p.name)
                    and p.name not in (first["id"], second["id"]))
            apk = new / first["artifacts"][0]["path"]
            st = apk.stat()
            apk.write_bytes(b"x" * st.st_size)
            os.utime(apk, ns=(st.st_atime_ns, st.st_mtime_ns))

        with patch.object(os, "fsync", change), self.assertRaisesRegex(ValueError, "提交索引"):
            self.run_build(True)
        self.assertEqual((self.folder / "index.json").read_bytes(), before)
        self.assertEqual(len(b.status(self.folder)["unindexed"]), 1)
        for old in (first, second):
            self.assertEqual(b.file_hash(Path(old["paths"][0])), old["artifacts"][0]["sha256"])

    def test_recheck_earlier_directory_while_reading_metadata(self):
        for change in ("same-size", "extra", "finder"):
            folder = b.mkdirs(self.root, change)
            child = b.mkdirs(folder, "android")
            apk = child / "binary"
            apk.write_bytes(b"original")
            meta = folder / "build-info.json"
            meta.write_bytes(b"{}")
            digest = b.digest

            def inject(f):
                if os.path.samestat(os.fstat(f.fileno()), meta.stat()):
                    if change == "same-size":
                        st = apk.stat()
                        apk.write_bytes(b"replaced")
                        os.utime(apk, ns=(st.st_atime_ns, st.st_mtime_ns))
                    else:
                        (child / (".DS_Store" if change == "finder" else "manual")).touch()
                return digest(f)

            with self.subTest(change=change), b.Storage() as store, patch.object(b, "digest", inject):
                with nullcontext() if change == "finder" else self.assertRaises(ValueError):
                    b.inventory(store.pin(folder))

    def test_replaced_index_during_scan_is_not_overwritten(self):
        for when in ("rotation", "publication", "retry"):
            folder = b.mkdirs(self.root, when, b.ANDROID)
            first, _ = (b.publish(folder, VERSION, 2, False) for _ in range(2))
            if when == "retry":
                b.publish(folder, VERSION, 2, False)
            index = folder / "index.json"
            other = folder / "unrelated"
            other.write_bytes(b'{"owner":"unrelated"}')
            fn = "check_published" if when == "publication" else "review_expired"
            check = getattr(b, fn)

            def swap(*args):
                check(*args)
                other.replace(index)

            with self.subTest(when=when), patch.object(b, fn, swap), \
                    self.assertRaisesRegex(ValueError, "旧索引发生变化"):
                if when == "retry":
                    b.retry_cleanup(folder, first["id"])
                else:
                    b.publish(folder, VERSION, 2, False)
            self.assertEqual(index.read_bytes(), b'{"owner":"unrelated"}')
            self.assertEqual(b.file_hash(Path(first["paths"][0])), first["artifacts"][0]["sha256"])

    def test_index_replace_boundary_and_interrupted_publication(self):
        for when in ("before", "after", "finalize", "restart", "rollback-full", "valid-restart"):
            folder = b.mkdirs(self.root, when, b.ANDROID)
            first, second = (b.publish(folder, VERSION, 2, False) for _ in range(2))
            index = folder / "index.json"
            before = index.read_bytes()
            replace = os.replace
            injected = []

            def race(src, dst, **kwargs):
                if when == "finalize" and dst == b.PUBLICATION and injected:
                    replace(src, dst, **kwargs)
                    (folder / injected[0] / first["artifacts"][0]["path"]).write_bytes(b"changed")
                    return
                if dst != "index.json" or injected:
                    if injected and when == "rollback-full" and dst == "index.json":
                        raise OSError("fixture full")
                    return replace(src, dst, **kwargs)
                # Resolve the guarded path before mutating, just like os.rename's audit event.
                name = os.fspath(src)
                key = json.loads((folder / name).read_bytes())["latest"]
                injected.append(key)
                if when != "before":
                    replace(name, dst, **kwargs)
                if when not in ("valid-restart", "finalize"):
                    (folder / key / first["artifacts"][0]["path"]).write_bytes(b"replaced")
                if when == "before":
                    replace(name, dst, **kwargs)
                if when in ("restart", "valid-restart"):
                    raise KeyboardInterrupt

            with self.subTest(when=when), patch.object(os, "replace", race), \
                    self.assertRaises((KeyboardInterrupt, OSError, ValueError)):
                b.publish(folder, VERSION, 2, True)
            self.assertEqual(len(injected), 1)
            if when in ("before", "after", "finalize"):
                self.assertEqual(index.read_bytes(), before)
            status = b.status(folder)
            if when == "valid-restart":
                self.assertEqual(status["latest"], injected[0])
                self.assertTrue(status["builds"][0]["held"])
                continue
            self.assertEqual(index.read_bytes(), before)
            self.assertEqual(status["latest"], second["id"])
            self.assertEqual(status["previous"], first["id"])
            self.assertIn(injected[0], status["unindexed"])
            for old in (first, second):
                self.assertEqual(b.file_hash(Path(old["paths"][0])), old["artifacts"][0]["sha256"])

    def test_interrupted_final_check_keeps_publication_recoverable(self):
        for case in ("interrupt", "disk-full"):
            folder = b.mkdirs(self.root, case, b.ANDROID)
            first, second = (b.publish(folder, VERSION, 2, False) for _ in range(2))
            index = folder / "index.json"
            before = index.read_bytes()
            replace = os.replace
            damaged = []

            def fail(src, dst, **kw):
                if damaged:
                    raise OSError("fixture full")
                if dst != b.PUBLICATION or index.read_bytes() == before:
                    return replace(src, dst, **kw)
                key = json.loads(index.read_bytes())["latest"]
                damaged.append(key)
                (folder / key / first["artifacts"][0]["path"]).write_bytes(b"changed")
                try:
                    replace(src, dst, **kw)
                finally:
                    if case == "interrupt":
                        raise KeyboardInterrupt

            with self.subTest(case=case), patch.object(os, "replace", fail), \
                    self.assertRaises(KeyboardInterrupt if case == "interrupt" else OSError):
                b.publish(folder, VERSION, 2, True)
            key, = damaged
            status = b.status(folder)
            self.assertEqual(status["latest"], second["id"])
            self.assertEqual(status["previous"], first["id"])
            self.assertEqual(index.read_bytes(), before)
            self.assertIn(key, status["unindexed"])

    def test_native_output_swap_cannot_write_through_link(self):
        for when in ("native-return", "SHA256SUMS", "build-info.json"):
            folder = b.mkdirs(self.root, when, b.ANDROID)
            foreign = b.mkdirs(self.root, when, "Releases")
            marker = b.mkdirs(foreign, "android") / "personal"
            marker.write_bytes(b"untouched")
            stage = None
            original_open = os.open

            def swap():
                stage.rename(foreign.parent / "moved")
                stage.symlink_to(foreign)

            def tool(cmd, env, lock):
                nonlocal stage
                stage = cmd[-1]
                (stage / "android").mkdir()
                (stage / "android" / b.installers(b.ANDROID, VERSION)[0]).write_bytes(b"test")
                if when == "native-return":
                    swap()

            def create(name, flags, *args, **kw):
                if name == when and flags & os.O_CREAT:
                    swap()
                return original_open(name, flags, *args, **kw)

            with self.subTest(when=when), patch.object(b, "build", real_build), \
                    patch.object(b, "inspect_apk"), patch.object(b, "run_build", tool), \
                    patch.object(os, "open", create), self.assertRaises(b.StorageChanged):
                b.publish(folder, VERSION, 2, False)
            self.assertTrue(stage.is_symlink())
            self.assertEqual(marker.read_bytes(), b"untouched")
            self.assertEqual(set(foreign.iterdir()), {marker.parent})
            self.assertFalse((folder / "index.json").exists())

    def test_inventory_rejects_changes_during_hashing(self):
        digest = b.digest
        for case in ("rewrite", "extra"):
            folder = b.mkdirs(self.root, case)
            artifact = folder / "file"
            artifact.write_bytes(b"test")
            original = artifact.stat()

            def change(f):
                sha = digest(f)
                if case == "extra":
                    (folder / "extra").touch()
                else:
                    artifact.write_bytes(b"edited")
                    os.utime(artifact, ns=(original.st_atime_ns, original.st_mtime_ns))
                return sha

            with b.Storage() as store, patch.object(b, "digest", change), self.assertRaises(ValueError):
                b.inventory(store.pin(folder))

    def test_foreign_and_replaced_files(self):
        outside = self.root / "outside"
        outside.write_text("safe")
        for kind in ("extra", "symlink", "changed"):
            x = self.run_build()
            artifact = Path(x["paths"][0])
            if kind == "extra":
                (artifact.parent / "personal").write_text("safe")
            elif kind == "symlink":
                artifact.unlink()
                artifact.symlink_to(outside)
            else:
                artifact.write_text("changed")
            with self.assertRaises(ValueError):
                b.change_hold(self.folder, x["id"], True)
            self.run_build()
            self.run_build()
            self.assertTrue(artifact.exists())
            self.assertEqual(outside.read_text(), "safe")

    def test_foreign_file_before_commit(self):
        def injected(stage, *args):
            artifacts = fake_build(stage, *args)
            (stage / "notes.txt").write_text("private")
            return artifacts

        with patch.object(b, "build", injected), self.assertRaises(ValueError):
            self.run_build()
        self.assertFalse(b.read_index(self.folder))
        self.assertEqual(next((self.folder.parent / ".native" / b.ANDROID).glob("*/notes.txt")).read_text(), "private")

    def test_swapped_parent(self):
        original = self.folder.parent
        moved = original.with_name("moved")
        x = self.run_build()
        original.rename(moved)
        original.symlink_to(moved)
        with self.assertRaises(OSError):
            b.open_directory(self.folder)
        self.assertTrue(Path(x["paths"][0]).exists())

    def test_links_and_traversal(self):
        (self.root / "alias").symlink_to(self.folder)
        with self.assertRaises(ValueError):
            b.mkdirs(self.root, "alias", "child")
        for name in ("../bad", "/bad", ".."):
            with self.assertRaises(ValueError):
                b.mkdirs(self.root, name)
            with self.assertRaises(ValueError):
                b.change_hold(self.folder, name, False)
        with b.install_state(self.folder) as (store, _):
            b.save(store, [dict(id="../Releases", held=False, snapshot="0"*64)])
        with self.assertRaises(ValueError):
            self.run_build()

    def test_concurrent_first_lock_open_joins_only_existing_file(self):
        real_open = os.open

        def lost_creation(path, flags, *args, **kwargs):
            if flags & os.O_CREAT:
                raise FileNotFoundError
            return real_open(path, flags, *args, **kwargs)

        path = self.root / "first.lock"
        with b.locked(path), patch.object(os, "open", lost_creation):
            with self.assertRaises(TimeoutError), b.locked(path, timeout=0):
                self.fail("ignored existing lock")
            with self.assertRaises(FileNotFoundError), b.locked(self.root / "missing"):
                self.fail("created a missing lock on retry")
        with b.Storage() as store:
            store.lock(store.pin(self.root), path.name)
            os.link(path, self.root / "other")
            with self.assertRaises(b.StorageChanged):
                store.check()

    def test_lock_timeout_and_recovery(self):
        path = self.root / "lock"
        with b.locked(path), self.assertRaises(TimeoutError):
            with b.locked(path, timeout=0):
                self.fail()
        with b.locked(path, timeout=0):
            pass

    @patch.object(b, "inspect_ipa")
    @patch.object(b, "inspect_apk")
    def test_archive(self, apk, ipa):
        src = b.mkdirs(self.root, "release")
        dest = b.mkdirs(self.root, "archives")
        hashes = {}
        for target, name in b.release_files(VERSION):
            path = src / name
            path.write_text(name)
            hashes[name] = b.file_hash(path)
        sums = src / "SHA256SUMS"
        sums.write_text("".join(f"{value}  {name}\n" for name, value in hashes.items()))
        archived = b.archive(dest, src, VERSION)
        receipt = json.loads(Path(archived["receipt"]).read_bytes())
        self.assertEqual(receipt["files"]["SHA256SUMS"], b.file_hash(sums))
        self.assertEqual(receipt["inode"], (dest / VERSION).stat().st_ino)
        self.assertEqual(sums.read_bytes(), (dest / VERSION / sums.name).read_bytes())
        with self.assertRaises(ValueError):
            b.archive(dest, src, VERSION)
        for target, name in b.release_files(VERSION):
            self.assertEqual((dest / VERSION / target / name).read_bytes(), (src / name).read_bytes())
        apk.assert_called_once_with(apk.call_args.args[0], VERSION, debug=False)
        (src / name).write_text("changed")
        with self.assertRaises(ValueError):
            b.archive(b.mkdirs(self.root, "another"), src, VERSION)
        self.assertFalse((self.root / "another" / VERSION).exists())

    @patch.object(b, "inspect_ipa")
    @patch.object(b, "inspect_apk")
    def test_archive_rejects_manifest_swapped_between_validation_and_copy(self, apk, ipa):
        src = b.mkdirs(self.root, "release")
        dest = b.mkdirs(self.root, "archives")
        names = [name for _, name in b.release_files(VERSION)]
        for name in names:
            (src / name).write_text(name)
        correct = "".join(f"{b.file_hash(src / n)}  {n}\n" for n in names).encode()
        sums = src / "SHA256SUMS"
        sums.write_bytes(b"stale")
        read = Path.read_bytes

        def swap(path):
            if path != sums:
                return read(path)
            sums.write_bytes(correct)
            data = read(path)
            sums.write_bytes(b"stale")
            return data

        with patch.object(Path, "read_bytes", swap), self.assertRaises(ValueError):
            b.archive(dest, src, VERSION)
        self.assertFalse((dest / VERSION).exists())
        self.assertFalse((dest / f".verified-{VERSION}.json").exists())
        apk.assert_not_called()
        ipa.assert_not_called()

    @patch.object(b, "inspect_ipa")
    @patch.object(b, "inspect_apk")
    def test_archive_matches_original_after_final_rename(self, apk, ipa):
        src = b.mkdirs(self.root, "release")
        names = list(b.release_files(VERSION))
        for _, name in names:
            (src / name).write_text(name)
        (src / "SHA256SUMS").write_text("".join(
            f"{b.file_hash(src / name)}  {name}\n" for _, name in names))
        rename = os.rename
        for target, name in [*names, ("", "SHA256SUMS")]:
            dest = b.mkdirs(self.root, name)

            def swap(stage, version, **kw):
                rename(stage, version, **kw)
                (dest / version / target / name).write_bytes(b"changed")

            with patch.object(os, "rename", swap), self.assertRaisesRegex(ValueError, "交付内容"):
                b.archive(dest, src, VERSION)
            with self.assertRaisesRegex(ValueError, "禁止覆盖"):
                b.archive(dest, src, VERSION)
            self.assertFalse((dest / f".verified-{VERSION}.json").exists())

        for case in ("rewrite", "extra", "finder"):
            dest = b.mkdirs(self.root, case)
            apk_path = dest / VERSION / b.ANDROID / names[0][1]
            ipa_path = dest / VERSION / b.DEVICE / names[1][1]
            digest = b.digest

            def inject(f):
                if ipa_path.exists() and os.path.samestat(os.fstat(f.fileno()), ipa_path.stat()):
                    if case == "rewrite":
                        st = apk_path.stat()
                        apk_path.write_bytes(b"x" * st.st_size)
                        os.utime(apk_path, ns=(st.st_atime_ns, st.st_mtime_ns))
                    else:
                        (apk_path.parent / (".DS_Store" if case == "finder" else "personal")).touch()
                return digest(f)

            with self.subTest(case=case), patch.object(b, "digest", inject), self.assertRaises(ValueError):
                b.archive(dest, src, VERSION)
            self.assertFalse((dest / f".verified-{VERSION}.json").exists())
            self.assertEqual((dest / VERSION / "SHA256SUMS").read_bytes(), (src / "SHA256SUMS").read_bytes())
            with self.assertRaisesRegex(ValueError, "禁止覆盖"):
                b.archive(dest, src, VERSION)
        for when in ("opening", "written"):
            dest = b.mkdirs(self.root, when)
            receipt = dest / f".verified-{VERSION}.json"
            original_open, original_write = os.open, b.write_new

            def change():
                (dest / VERSION / b.ANDROID / names[0][1]).write_bytes(b"swap")

            def opening(name, flags, *args, **kwargs):
                if when == "opening" and name == receipt.name:
                    change()
                return original_open(name, flags, *args, **kwargs)

            def written(parent, name, *args, **kwargs):
                original_write(parent, name, *args, **kwargs)
                if when == "written" and name == receipt.name:
                    change()

            with self.subTest(when=when), patch.object(os, "open", opening), \
                    patch.object(b, "write_new", written), self.assertRaisesRegex(ValueError, "扫描期间"):
                b.archive(dest, src, VERSION)
            if when == "opening":
                self.assertEqual(receipt.read_bytes(), b"")
            else:
                entry = b.ANDROID + "/" + names[0][1]
                self.assertNotEqual(json.loads(receipt.read_bytes())["files"][entry],
                                    b.file_hash(dest / VERSION / entry))
            with self.assertRaisesRegex(ValueError, "禁止覆盖"):
                b.archive(dest, src, VERSION)

        self.assertTrue(ipa.call_args.kwargs["native"])

    def test_archive_requires_unsigned_device_binaries(self):
        ipa = self.root / "fixture.ipa"
        prefix = "Payload/Xiaomu.app/"
        info = dict(CFBundleIdentifier=b.APP, CFBundleShortVersionString=VERSION, CFBundleExecutable="Xiaomu",
                    UILaunchScreen=dict(UIColorName="LaunchBackground", UIImageName="LaunchImage"))
        with zipfile.ZipFile(ipa, "w") as z:
            z.writestr(prefix + "Info.plist", plistlib.dumps(info))
            for n in ("Xiaomu", "Frameworks/Libmpv.framework/Libmpv", "Frameworks/Mobilempv.framework/Mobilempv"):
                z.writestr(prefix + n, b"fixture")
        for case in ("wrong-platform", "signed", "rpath", "ok"):
            def output(*args):
                if args[0] == "otool":
                    return "" if case == "rpath" else "path @executable_path/Frameworks (offset 12)"
                if args[1] == "lipo":
                    return "arm64"
                return "platform IOSSIMULATOR" if case == "wrong-platform" else "platform IOS"
            signed = case == "signed"
            report = subprocess.CompletedProcess([], int(not signed), "", "" if signed else "code object is not signed at all")
            with patch.object(mp, "output", output), patch.object(subprocess, "run", return_value=report):
                if case == "ok":
                    mp.inspect_ipa(ipa, VERSION, native=True)
                else:
                    with self.assertRaises(ValueError):
                        mp.inspect_ipa(ipa, VERSION, native=True)

    def test_shell_entry(self):
        # Two real shell processes share a disposable Git repo and stub MyGo.
        scripts = b.mkdirs(self.root, "scripts")
        for name in ("build-test.sh", "local_build.py", "build_lock.py", "android_install.py", "mobile_package.py", "install-test.sh"):
            shutil.copyfile(Path("scripts") / name, scripts / name)
        (self.root / "mygo.json").write_text(json.dumps(dict(version=VERSION, identifier=b.APP, ios=dict(distribution="unsigned"), out="build")))
        env = dict(os.environ, HOME=str(self.root), PATH=str(self.root) + ":" + os.environ["PATH"],
                   MYGO_UPDATER_PRIVATE_KEY="fixture", XIAOMU_UPDATE_KEY_FILE="fixture",
                   GIT_CONFIG_NOSYSTEM="1")
        for args in (["init", "-q"], ["-c", "user.name=Test", "-c", "user.email=test@example.com",
                                   "commit", "--allow-empty", "-qm", "fixture"]):
            subprocess.run(["git", *args], cwd=self.root, env=env, check=True)
        sdk = b.mkdirs(self.root, "sdk")
        b.mkdirs(sdk, "platforms")
        tools = b.mkdirs(sdk, "build-tools", "36.0.0")
        env["ANDROID_HOME"] = str(sdk)
        env["MYGO_ANDROID_KEY_PASSWORD"] = "fixture"
        (tools / "aapt").write_text('''#!/bin/sh
echo "package: name='dev.arixbit.xiaomu' versionCode='10203' versionName='1.2.3'"
echo "native-code: 'arm64-v8a'"
''')
        (tools / "apksigner").write_text('''#!/bin/sh
echo 'Signer #1 certificate DN: CN=Android Debug, O=Android'
echo 'Signer #1 certificate SHA-256 digest: ''' + "a"*64 + "'\n")
        for script in tools.iterdir():
            script.chmod(0o700)
        (scripts / "mygo-android.sh").write_text(r'''set -eu
test "$1 $2 $3 $4" = "build -platform android/arm64 -o"
test -z "${MYGO_UPDATER_PRIVATE_KEY:-}${MYGO_ANDROID_KEY_PASSWORD:-}${XIAOMU_UPDATE_KEY_FILE:-}"
mkdir occupied
python3 - "$5" <<'STUB'
from pathlib import Path
import sys, time, zipfile
time.sleep(.15)
d = Path(sys.argv[1]) / "android"
d.mkdir()
with zipfile.ZipFile(d / "xiaomu-1.2.3.apk", "w") as z:
    for n in ("libmygoapp.so", "libmpv.so", "libmpv_bridge.so"):
        z.writestr("lib/arm64-v8a/"+n, b"\x7fELF\x02\x01"+bytes(12)+b"\xb7\0")
STUB
rmdir occupied
''')

        def invoke(_):
            raw = subprocess.check_output(["sh", "scripts/build-test.sh", "android-arm64", "--hold"],
                                          env=env, cwd=self.root, timeout=20)
            return json.loads(raw)

        with ThreadPoolExecutor(max_workers=2) as pool:
            a, c = pool.map(invoke, range(2))
        self.assertNotEqual(a["id"], c["id"])
        for info in (a, c):
            self.assertTrue(info["held"])
            for path in info["paths"]:
                self.assertTrue(Path(path).is_file())
                self.assertIn(info["id"], Path(path).parts)

        def manage(*args, token=""):
            raw = subprocess.check_output(["sh", "scripts/build-test.sh", "android-arm64", *args],
                                          input=token.encode(), env=env, cwd=self.root, timeout=20)
            return json.loads(raw)
        # Exercise the public install wrapper without ever resolving a real adb.
        adb = self.root / "adb"
        adb.write_text('''#!/bin/sh
set -eu
case "$*" in
    "devices -l") echo "List of devices attached"; echo "fixture device transport_id:7";;
    "-t 7 get-serialno") echo fixture;;
    "-t 7 shell getprop ro.kernel.qemu") echo 0;;
    "-t 7 shell getprop ro.product.cpu.abilist") echo arm64-v8a;;
    "-t 7 shell pm list packages -f dev.arixbit.xiaomu")
        if [ -f selected ]; then echo package:/data/app/test/base.apk=dev.arixbit.xiaomu; fi;;
    "-t 7 shell -T pm install -r -S "*)
        test "$#" -eq 9
        cat > selected
        test "$(wc -c < selected)" -eq "$9"
        echo Success;;
    "-t 7 pull /data/app/test/base.apk "*) cp selected "$5";;
    *) exit 1;;
esac
''')
        adb.chmod(0o700)
        result = subprocess.check_output(
            ["sh", "scripts/install-test.sh", b.ANDROID, a["id"], "--device", "fixture"],
            input=a["hold_token"].encode(), env=env, cwd=self.root, timeout=20)
        self.assertEqual(json.loads(result)["installation"], "verified")
        self.assertEqual((self.root / "selected").read_bytes(), Path(a["paths"][0]).read_bytes())
        self.assertNotIn(a["hold_token"].encode(), result)
        other = manage("--pin", a["id"])
        self.assertTrue(manage("--unpin", a["id"], token=a["hold_token"])["held"])
        self.assertFalse(manage("--unpin", a["id"], token=a["hold_token"])["released"])
        self.assertFalse(manage("--unpin", a["id"], token=other["hold_token"])["held"])
        token = b.secrets.token_hex(32)
        pin = manage("--pin", a["id"], "--token-stdin", token=token)
        self.assertNotIn(token, json.dumps(pin))
        self.assertEqual(manage("--status", "--token-stdin", token=token),
                         dict(id=a["id"], held=True, target=b.ANDROID))
        self.assertTrue(manage("--unpin", a["id"], token=token)["released"])
        self.assertFalse(manage("--status", "--token-stdin", token=token)["held"])
        self.assertEqual(len(manage("--status")["builds"]), 2)

    def test_finder_before_and_after_publication(self):
        def finder(stage, *args):
            artifacts = fake_build(stage, *args)
            (stage / ".DS_Store").write_bytes(b"before")
            return artifacts

        with patch.object(b, "build", finder):
            x = self.run_build(True)
        root = self.folder / x["id"]
        (root / ".DS_Store").write_bytes(b"after")
        (root / self.folder.name / ".DS_Store").write_bytes(b"finder")
        self.assertFalse(b.change_hold(self.folder, x["id"], False, x["hold_token"])["held"])
        self.run_build()
        self.run_build()
        self.assert_deferred(x)
        self.assertTrue((root / ".DS_Store").exists())

    def test_finder_is_exact_regular_single_link_only(self):
        outside = self.root / "outside"
        outside.write_text("keep")
        for kind in ("symlink", "hardlink", "fifo", "directory", "unknown"):
            with self.subTest(kind=kind):
                x = self.run_build()
                root = self.folder / x["id"]
                path = root / ".DS_Store"
                if kind == "symlink":
                    path.symlink_to(outside)
                elif kind == "hardlink":
                    os.link(outside, path)
                elif kind == "fifo":
                    os.mkfifo(path)
                elif kind == "directory":
                    path.mkdir()
                else:
                    path.write_text("metadata")
                    (root / ".DS_Store.backup").write_text("personal")
                with self.assertRaises(ValueError):
                    b.change_hold(self.folder, x["id"], True)
                self.run_build()
                self.run_build()
                row = next(r for r in b.status(self.folder)["builds"] if r["id"] == x["id"])
                self.assertEqual(row["state"], "blocked")
                self.assertTrue(path.exists())
                self.assertTrue(Path(x["paths"][0]).is_file())
                self.assertEqual(outside.read_text(), "keep")

    def test_blocked_cleanup_only_retries_by_id(self):
        x = self.run_build()
        root = self.folder / x["id"]
        notes = root / ".notes"
        notes.write_text("keep")
        self.run_build()
        latest = self.run_build()
        for key in (x["id"], latest["id"], "../../unsafe"):
            with self.assertRaises(ValueError):
                b.retry_cleanup(self.folder, key)
        self.assertTrue(notes.exists())
        notes.rename(self.root / "rescued")
        self.run_build()
        self.assertTrue(root.exists())
        self.assertEqual(b.retry_cleanup(self.folder, x["id"])["cleanup"], "deferred")
        self.assert_deferred(x)
        self.assertEqual((self.root / "rescued").read_text(), "keep")

    def test_crash_during_cleanup_and_pending_lookup(self):
        x = self.run_build()
        self.run_build()
        with patch.object(b, "review_expired", side_effect=KeyboardInterrupt), self.assertRaises(KeyboardInterrupt):
            self.run_build()
        with patch.object(b, "build", side_effect=OSError), self.assertRaises(OSError):
            self.run_build()
        orphan = self.folder / uuid.uuid4().hex
        orphan.mkdir()
        data = b.status(self.folder)
        self.assertEqual(data["builds"][-1]["state"], "success")
        self.assertEqual(len(data["unindexed"]), 2)
        self.assertIn(orphan.name, data["unindexed"])
        self.assertEqual(len(data["native_pending"]), 1)
        with self.assertRaises(ValueError):
            b.retry_cleanup(self.folder, orphan.name)
        with self.assertRaises(ValueError):
            b.retry_cleanup(self.folder, x["id"])
        self.assertTrue(orphan.exists())
        self.assertTrue((self.folder.parent / ".native" / self.folder.name / data["native_pending"][0]).exists())

    def test_root_directory_replaced(self):
        x = self.run_build()
        root = self.folder / x["id"]
        old = self.root / "old"
        root.rename(old)
        root.mkdir()
        for item in old.iterdir():
            item.rename(root / item.name)
        with self.assertRaises(ValueError):
            b.change_hold(self.folder, x["id"], True)
        self.run_build()
        self.run_build()
        self.assertTrue(Path(x["paths"][0]).exists())

    def test_distinct_holders_and_repeated_release(self):
        x = self.run_build(True)
        key = x["id"]
        second = b.change_hold(self.folder, key, True)
        self.assertNotEqual(x["hold_token"], second["hold_token"])
        with self.assertRaises(ValueError):
            b.change_hold(self.folder, key, False)
        for expected in (True, False):
            result = b.change_hold(self.folder, key, False, x["hold_token"])
            self.assertEqual(result["released"], expected)
            self.assertTrue(result["held"])
        self.run_build()
        self.run_build()
        self.assertTrue(Path(x["paths"][0]).exists())
        for data in ((self.folder / "index.json").read_text(), json.dumps(b.status(self.folder)),
                     (self.folder / key / "build-info.json").read_text()):
            self.assertNotIn(second["hold_token"], data)
        self.assertFalse(b.change_hold(self.folder, key, False, second["hold_token"])["held"])
        self.run_build()
        self.assert_deferred(x)

    def test_install_owner_and_concurrent_holders(self):
        self.folder = b.mkdirs(self.folder.parent, "android-arm64")
        x = self.run_build(True)
        key, token = x["id"], x["hold_token"]
        session = b.installation(self.folder, key, "begin", token)["session"]
        with ThreadPoolExecutor(max_workers=4) as pool:
            pins = list(pool.map(lambda _: b.change_hold(self.folder, key, True), range(4)))
            with self.assertRaises(ValueError):
                b.installation(self.folder, key, "end", pins[0]["hold_token"], session)
            futures = [pool.submit(b.change_hold, self.folder, key, False, pin["hold_token"])
                       for pin in pins]
            futures += [pool.submit(self.run_build) for _ in range(2)]
            for future in futures:
                future.result()
        row = b.status(self.folder)["builds"][-1]
        self.assertTrue(row["installing"])
        self.assertEqual(row["hold_count"], 1)
        with self.assertRaises(ValueError):
            b.change_hold(self.folder, key, False, token)
        b.installation(self.folder, key, "end", token, session)
        self.assertFalse(b.change_hold(self.folder, key, False, token)["held"])

    def test_legacy_index_preserves_old_hold(self):
        x = self.run_build(True)
        y = self.run_build()
        path = self.folder / "index.json"
        data = json.loads(path.read_bytes())
        data["owner"] = f"{b.PROJECT}/{self.folder.name}/v1"
        data["builds"] = [{k: r[k] for k in ("id", "held", "snapshot")} for r in data["builds"]]
        path.write_text(json.dumps(data))
        self.assertTrue(b.status(self.folder)["builds"][-1]["legacy"])
        self.assertEqual(json.loads(path.read_bytes()), data)
        pin = b.change_hold(self.folder, x["id"], True)
        b.change_hold(self.folder, x["id"], False, pin["hold_token"])
        self.run_build()
        self.run_build()
        self.assertTrue(Path(x["paths"][0]).exists())
        self.assertTrue(Path(y["paths"][0]).exists())
        self.assertTrue(json.loads(path.read_bytes())["owner"].endswith("/v3"))
        self.assertFalse(b.status(self.folder)["builds"][-1]["identity_recorded"])

    def test_missing_retired_directory_can_be_acknowledged_by_id(self):
        x = self.run_build()
        self.run_build()
        self.run_build()
        moved = self.root / "preserved"
        (self.folder / x["id"]).rename(moved)
        self.assertEqual(b.retry_cleanup(self.folder, x["id"])["cleanup"], "already-absent")
        self.assertEqual(len(b.read_index(self.folder)), 2)
        self.assertTrue((moved / "build-info.json").exists())

    def test_finder_cross_device_is_rejected(self):
        x = self.run_build(True)
        root = self.folder / x["id"]
        (root / ".DS_Store").write_bytes(b"finder")
        original = os.stat

        def different_device(name, *args, **kwargs):
            s = original(name, *args, **kwargs)
            if name == ".DS_Store":
                fields = list(s)
                fields[2] += 1  # st_dev
                return os.stat_result(fields)
            return s

        with patch.object(os, "stat", different_device), self.assertRaisesRegex(ValueError, "跨卷"):
            b.change_hold(self.folder, x["id"], False, x["hold_token"])
        self.assertEqual(b.status(self.folder)["builds"][0]["hold_count"], 1)

    def test_retirement_and_retry_never_remove_or_move_a_build(self):
        first = self.run_build()
        self.run_build()
        key = first["id"]
        root = self.folder / key
        (root / ".DS_Store").write_bytes(b"finder")
        before = {p.relative_to(root): p.read_bytes() for p in root.rglob("*") if p.is_file()}
        rename = os.rename

        def publishing_only(src, dest, **kw):
            self.assertTrue(src.startswith(".pending-"))
            self.assertNotEqual(src, key)
            rename(src, dest, **kw)

        with patch.object(os, "rename", publishing_only), \
                patch.object(os, "unlink", side_effect=AssertionError("no unlink")), \
                patch.object(os, "rmdir", side_effect=AssertionError("no rmdir")):
            self.assertEqual(self.run_build()["cleanup_pending"], [key])
            for _ in range(2):
                self.assertFalse(b.retry_cleanup(self.folder, key)["removed"])
        self.assert_deferred(first)
        self.assertEqual(before, {p.relative_to(root): p.read_bytes() for p in root.rglob("*") if p.is_file()})

    def test_retry_never_deletes_replaced_or_edited_files(self):
        for kind in ("replaced", "same-inode", "extra"):
            first = self.run_build()
            self.run_build()
            self.run_build()
            path = Path(first["paths"][0])
            old = path.stat()
            if kind == "replaced":
                path.rename(self.root / "original")
            if kind == "extra":
                path = path.parent / "personal"
            path.write_bytes(b"z" * old.st_size)
            os.utime(path, ns=(old.st_atime_ns, old.st_mtime_ns))
            with self.assertRaises(ValueError):
                b.retry_cleanup(self.folder, first["id"])
            self.assertEqual(path.read_bytes(), b"z" * old.st_size)

    def test_historical_quarantines_stay_intact_until_manually_resolved(self):
        for phase in ("before-move", "intact", "partial", "empty", "foreign"):
            folder = b.mkdirs(self.root, phase, b.ANDROID)
            first = b.publish(folder, VERSION, 2, False)
            key = first["id"]
            q = uuid.uuid4().hex
            box = b.mkdirs(folder, ".cleanup-" + q)
            with b.install_state(folder) as (store, _):
                rows = b.read_index(folder)
                rows[0].update(quarantine=q, cleanup="queued", box_inode=box.stat().st_ino)
                if phase in ("intact", "partial"):
                    (folder / key).rename(box / "tree")
                    if phase == "partial":
                        (box / "tree/build-info.json").rename(self.root / "old-info")
                if phase == "empty":
                    (folder / key).rename(self.root / "moved")
                    rows[0]["emptied"] = True
                if phase == "foreign":
                    box.rename(self.root / "saved")
                    box.mkdir(mode=0o700)
                b.save(store, rows)
            before = {p.relative_to(box): p.read_bytes() for p in box.rglob("*") if p.is_file()}
            with self.assertRaises(ValueError):
                b.retry_cleanup(folder, key)
            self.assertTrue(box.is_dir())
            self.assertEqual(before, {p.relative_to(box): p.read_bytes() for p in box.rglob("*") if p.is_file()})
            self.assertEqual(b.status(folder)["builds"][0]["state"], "blocked")

    def test_prepared_hold_survives_lost_response(self):
        token = b.secrets.token_hex(32)
        rotate = b.rotate

        def interrupt(*args):
            rotate(*args)
            raise KeyboardInterrupt

        with patch.object(b, "rotate", interrupt), self.assertRaises(KeyboardInterrupt):
            b.publish(self.folder, VERSION, 2, True, token=token)
        receipt = b.status(self.folder, token)
        self.assertTrue(receipt["held"])
        key = receipt["id"]
        self.assertNotIn(token, (self.folder / "index.json").read_text())
        with self.assertRaises(ValueError):
            b.change_hold(self.folder, key, True, token)
        other = b.secrets.token_hex(32)
        self.assertIsNone(b.status(self.folder, other)["id"])
        self.assertNotIn("hold_token", b.change_hold(self.folder, key, True, other))
        self.assertTrue(b.change_hold(self.folder, key, False, other)["held"])
        self.assertFalse(b.change_hold(self.folder, key, False, token)["held"])
        self.assertIsNone(b.status(self.folder, token)["id"])

    def test_relocated_target_stops_publication_and_retry(self):
        for when in ("after-save", "replace", "retry", "lock", "ancestor"):
            folder = b.mkdirs(self.root, when, b.ANDROID)
            first, _ = (b.publish(folder, VERSION, 2, False) for _ in range(2))
            if when == "retry":
                b.publish(folder, VERSION, 2, False)
            archive = b.mkdirs(self.root, "archive", when)
            (archive / "index.json").write_bytes(b"unrelated")
            moved = self.root / ("moved-" + when)
            save, replace = b.save, os.replace

            def move():
                if when == "lock":
                    (folder / ".index.lock").rename(moved)
                    (folder / ".index.lock").touch()
                else:
                    target = folder.parent if when == "ancestor" else folder
                    target.rename(moved)
                    target.symlink_to(archive)

            def saved(*args):
                save(*args)
                if when in ("after-save", "lock"):
                    move()

            def replacing(*args, **kw):
                if when in ("replace", "retry", "ancestor"):
                    move()
                replace(*args, **kw)

            with patch.object(b, "save", saved), patch.object(os, "replace", replacing), \
                    self.assertRaises(b.StorageChanged):
                if when == "retry":
                    b.retry_cleanup(folder, first["id"])
                else:
                    b.publish(folder, VERSION, 2, False)
            self.assertEqual((archive / "index.json").read_bytes(), b"unrelated")
            old = folder if when == "lock" else moved / folder.name if when == "ancestor" else moved
            self.assertEqual(b.file_hash(old / first["id"] / first["artifacts"][0]["path"]),
                             first["artifacts"][0]["sha256"])

    def test_v1_swapped_root_never_auto_adopted(self):
        x = self.run_build()
        key = x["id"]
        record = b.read_index(self.folder)[0]
        old = {k: record[k] for k in ("id", "held", "snapshot")}
        (self.folder / "index.json").write_text(json.dumps(dict(
            owner=f"{b.PROJECT}/{self.folder.name}/v1", builds=[old], latest=key, previous=None)))
        root = self.folder / key
        moved = self.root / "original"
        root.rename(moved)
        root.mkdir()
        for item in list(moved.iterdir()):
            item.rename(root / item.name)
        pin = b.change_hold(self.folder, key, True)
        b.change_hold(self.folder, key, False, pin["hold_token"])
        self.run_build()
        self.run_build()
        self.assertTrue(Path(x["paths"][0]).exists())
        self.assertFalse(b.status(self.folder)["builds"][-1]["identity_recorded"])
        with self.assertRaises(ValueError):
            b.retry_cleanup(self.folder, key)

    def test_retirement_and_success_commit_together(self):
        first = self.run_build()
        self.run_build()
        before = (self.folder / "index.json").read_bytes()
        with patch.object(b, "save", side_effect=OSError("fixture full")), self.assertRaises(OSError):
            self.run_build(True)
        self.assertEqual((self.folder / "index.json").read_bytes(), before)
        self.assertTrue(Path(first["paths"][0]).exists())
        result = self.run_build(True)
        self.assertEqual(result["cleanup_pending"], [first["id"]])
        self.assertTrue(b.change_hold(self.folder, result["id"], False, result["hold_token"])["released"])

    def prepare_install(self):
        self.folder = b.mkdirs(self.folder.parent, "android-arm64")
        x = self.run_build(True)
        return x["id"], x["hold_token"]

    def test_previous_end_cannot_release_next_installation(self):
        key, token = self.prepare_install()
        first = b.installation(self.folder, key, "begin", token)["session"]
        b.installation(self.folder, key, "end", token, first)
        second = b.installation(self.folder, key, "begin", token)["session"]
        self.assertNotEqual(first, second)
        for stale in (None, first):
            with self.assertRaises(ValueError):
                b.installation(self.folder, key, "end", token, stale)
        with self.assertRaises(ValueError):
            b.change_hold(self.folder, key, False, token)
        self.run_build()
        self.run_build()
        self.assertTrue((self.folder / key).is_dir())
        self.assertEqual(b.status(self.folder)["host_install"]["session"], second)
        b.installation(self.folder, key, "end", token, second)

    def test_failed_install_commit_rolls_back_host(self):
        key, token = self.prepare_install()
        with patch.object(b, "save", side_effect=OSError("fixture full")), self.assertRaises(OSError):
            b.installation(self.folder, key, "begin", token)
        self.assertIsNone(b.status(self.folder)["host_install"])
        self.assertTrue(b.change_hold(self.folder, key, False, token)["released"])
        other = self.run_build(True)
        self.assertTrue(b.installation(self.folder, other["id"], "begin", other["hold_token"])["session"])

    def check_host_only_recovery(self, key, token, peer):
        status = b.status(self.folder)
        host = status["host_install"]
        self.assertFalse(host["matched"])
        self.assertNotIn("installing", b.read_index(self.folder)[0])
        self.assertTrue(status["builds"][0]["installing"])
        self.assertEqual(status["builds"][0]["session"], host["session"])
        with self.assertRaises(ValueError):
            b.change_hold(self.folder, key, False, token)
        with self.assertRaises(ValueError):
            b.installation(self.folder, key, "end", peer, host["session"])
        self.assertTrue(b.change_hold(self.folder, key, False, peer)["held"])
        other = self.run_build(True)
        with self.assertRaises(ValueError):
            b.installation(self.folder, other["id"], "begin", other["hold_token"])
        b.installation(self.folder, key, "end", token, host["session"])
        self.assertTrue(b.change_hold(self.folder, key, False, token)["released"])
        booking = b.installation(self.folder, other["id"], "begin", other["hold_token"])
        self.assertTrue(b.status(self.folder)["host_install"]["matched"])
        b.installation(self.folder, other["id"], "end", other["hold_token"], booking["session"])
        self.assertIsNone(b.status(self.folder)["host_install"])

    def test_begin_index_write_and_rollback_failure(self):
        key, token = self.prepare_install()
        peer = b.change_hold(self.folder, key, True)["hold_token"]
        reservation = self.root / "xiaomu-install.json"
        replace = os.replace

        def fail_index(src, dst, **kwargs):
            if dst == "index.json":
                self.assertTrue(reservation.is_file())
                raise OSError("index full")
            return replace(src, dst, **kwargs)

        with patch.object(os, "replace", fail_index), \
                patch.object(os, "unlink", side_effect=OSError("busy")) as unlink, \
                self.assertRaises(OSError):
            b.installation(self.folder, key, "begin", token)
        self.assertEqual(unlink.call_args.args, (b.RESERVATION,))
        unlink.assert_called_once()
        self.check_host_only_recovery(key, token, peer)

    def test_end_host_unlink_failure(self):
        key, token = self.prepare_install()
        peer = b.change_hold(self.folder, key, True)["hold_token"]
        session = b.installation(self.folder, key, "begin", token)["session"]
        with patch.object(os, "unlink", side_effect=OSError("busy")) as unlink, \
                self.assertRaises(OSError):
            b.installation(self.folder, key, "end", token, session)
        self.assertEqual(unlink.call_args.args, (b.RESERVATION,))
        unlink.assert_called_once()
        self.check_host_only_recovery(key, token, peer)

    def test_interrupted_install_protects_hold_and_recovers(self):
        key, token = self.prepare_install()
        with patch.object(b, "save", side_effect=KeyboardInterrupt), self.assertRaises(KeyboardInterrupt):
            b.installation(self.folder, key, "begin", token)
        host = b.status(self.folder)["host_install"]
        self.assertFalse(host["matched"])
        with self.assertRaises(ValueError):
            b.change_hold(self.folder, key, False, token)
        with self.assertRaises(ValueError):
            b.installation(self.folder, key, "end", token, uuid.uuid4().hex)
        b.installation(self.folder, key, "end", token, host["session"])
        session = b.installation(self.folder, key, "begin", token)["session"]
        with patch.object(os, "unlink", side_effect=OSError), self.assertRaises(OSError):
            b.installation(self.folder, key, "end", token, session)
        with self.assertRaises(ValueError):
            b.change_hold(self.folder, key, False, token)
        b.installation(self.folder, key, "end", token, session)
        self.assertTrue(b.change_hold(self.folder, key, False, token)["released"])

    def test_v2_upgrade_preserves_holds_and_trusted_identity(self):
        x = self.run_build(True)
        path = self.folder / "index.json"
        data = json.loads(path.read_bytes())
        data["owner"] = f"{b.PROJECT}/{self.folder.name}/v2"
        path.write_text(json.dumps(data))
        self.run_build()
        self.run_build()
        self.assertTrue(Path(x["paths"][0]).exists())
        self.assertTrue(b.status(self.folder)["builds"][-1]["identity_recorded"])
        b.change_hold(self.folder, x["id"], False, x["hold_token"])
        self.run_build()
        self.assert_deferred(x)

    def test_cli_requires_matching_install_session(self):
        from io import StringIO

        key, token = self.prepare_install()
        def invoke(*args):
            with patch.object(b.sys, "stdin", StringIO(token + "\n")), \
                    patch.object(b.sys, "argv", ["build-test.sh", self.folder.name, *args]), \
                    patch.object(Path, "home", return_value=self.root), \
                    patch.object(b, "storage", return_value=self.folder.parent):
                return b.main()

        booking = invoke("--begin-install", key)
        with self.assertRaises(ValueError):
            invoke("--end-install", key)
        with self.assertRaises(ValueError):
            invoke("--end-install", key, "--session", uuid.uuid4().hex)
        self.assertTrue(invoke("--status")["host_install"]["matched"])
        self.assertEqual(invoke("--end-install", key, "--session", booking["session"])["installation"], "ended")
        self.assertTrue(invoke("--unpin", key)["released"])

    def ci_fixture(self, case="ok"):
        sha = "c" * 40
        run = dict(id=17, head_sha=sha, head_branch="main", run_attempt=2, event="push",
                   path=".github/workflows/build.yml", status="completed", conclusion="success",
                   head_repository={"full_name": "arixbit/xiaomu-mobile"})
        apk, ipa = b"release APK", b"unsigned IPA"
        files = {f"xiaomu-{VERSION}.apk": apk, f"xiaomu-{VERSION}.ipa": ipa}
        sums = "".join(f"{hashlib.sha256(data).hexdigest()}  {name}\n" for name, data in files.items())
        files["SHA256SUMS"] = sums.encode()
        if case == "extra":
            files["other"] = b"extra"
        if case == "missing":
            del files[f"xiaomu-{VERSION}.ipa"]
        if case in ("apk", "ipa", "manifest"):
            files["SHA256SUMS" if case == "manifest" else f"xiaomu-{VERSION}.{case}"] += b"changed"
        buf = io.BytesIO()
        with zipfile.ZipFile(buf, "w") as z:
            for name, data in files.items():
                z.writestr(name, data)
        blob = buf.getvalue()
        artifact = dict(id=29, name=f"xiaomu-release-{sha}-2", expired=False,
                        workflow_run=dict(id=17, head_sha=sha), size_in_bytes=len(blob),
                        digest="sha256:" + hashlib.sha256(blob).hexdigest())
        if case == "failed":
            run["conclusion"] = "failure"
        if case == "wrong-workflow":
            run["path"] = "other.yml"
        if case == "foreign":
            run["head_repository"]["full_name"] = "other/repo"
        if case == "branch":
            run["head_branch"] = "other"
        if case == "wrong-commit":
            run["head_sha"] = "d" * 40
        if case == "stale":
            run["run_attempt"] = 3
        if case == "expired":
            artifact["expired"] = True
        if case == "other-run":
            artifact["workflow_run"]["id"] = 18
        if case == "oversize":
            artifact["size_in_bytes"] = 1 << 31
        if case == "zip":
            blob = blob[:-1] + b"X"
        return ("17", sha, "29"), [json.dumps(run).encode(), json.dumps(artifact).encode(), blob], apk

    def test_ci_release_provenance_and_bundle(self):
        for case in ("failed", "wrong-workflow", "foreign", "branch", "wrong-commit", "stale", "expired",
                     "other-run", "zip", "oversize", "missing", "extra", "apk", "ipa", "manifest"):
            args, responses, _ = self.ci_fixture(case)
            with self.subTest(case=case), patch.object(b, "github_api", side_effect=responses), \
                    patch.object(b, "inspect_ipa"), self.assertRaises(ValueError):
                b.fetch_release(VERSION, *args)
        with patch.object(b, "github_api") as api, self.assertRaises(ValueError):
            b.fetch_release(VERSION, "17", "short", "29")
        api.assert_not_called()

    def test_ci_pr_requires_current_same_repo_head_and_manual_build(self):
        args, responses, apk = self.ci_fixture()
        run = dict(json.loads(responses[0]), head_branch="feat/clock", event="workflow_dispatch")
        repo = dict(full_name="arixbit/xiaomu-mobile")
        head = dict(ref=run["head_branch"], sha=args[1], repo=repo)
        pr = dict(number=21, state="open", draft=False, head=head, base=dict(ref="main", repo=repo))
        with patch.object(b, "github_api", return_value=json.dumps(run)) as api, self.assertRaises(ValueError):
            b.fetch_release(VERSION, *args)
        api.assert_called_once_with("actions/runs/17")
        for description, build, pull in (
                ("push", dict(run, event="push"), pr), ("other PR", run, dict(pr, number=22)),
                ("closed", run, dict(pr, state="closed")), ("draft", run, dict(pr, draft=True)),
                ("wrong base", run, dict(pr, base=dict(ref="dev", repo=repo))),
                ("fork", run, dict(pr, head=dict(head, repo=dict(full_name="other/repo")))),
                ("stale", run, dict(pr, head=dict(head, sha="d" * 40))),
                ("other branch", run, dict(pr, head=dict(head, ref="other")))):
            with self.subTest(case=description), patch.object(b, "github_api", side_effect=[
                    json.dumps(build), json.dumps(pull)]), self.assertRaises(ValueError):
                b.fetch_release(VERSION, *args, pr="21")
        with patch.object(b, "github_api", side_effect=[json.dumps(run), json.dumps(pr), *responses[1:]]) as api, \
                patch.object(b, "inspect_ipa"):
            data, ci = b.fetch_release(VERSION, *args, pr="21")
        self.assertEqual([call.args[0] for call in api.call_args_list], [
            "actions/runs/17", "pulls/21", "actions/artifacts/29", "actions/artifacts/29/zip"])
        self.assertEqual((data, ci["pr"], ci["branch"], ci["commit"]), (apk, 21, head["ref"], head["sha"]))

    def test_ci_pr_needs_explicit_release_and_numeric_id(self):
        with patch.object(b.sys, "argv", ["build-test.sh", b.ANDROID, "--ci-pr", "21"]), \
                patch.object(b, "github_api") as api, patch.object(b, "publish") as publish, self.assertRaises(ValueError):
            b.main()
        api.assert_not_called()
        publish.assert_not_called()
        args, _, _ = self.ci_fixture()
        with patch.object(b, "github_api") as api, self.assertRaises(ValueError):
            b.fetch_release(VERSION, *args, pr="21/other")
        api.assert_not_called()

    def test_ci_release_rejects_signer_or_copy_change_before_registration(self):
        token = b.secrets.token_hex(32)
        apk = b"release"
        for case in ("signer", "swap"):
            def inspect(path, version, *, debug):
                self.assertFalse(debug)
                if case == "swap":
                    path.write_bytes(b"changed")
                    return mp.RELEASE_CERT_SHA256
                return "b"*64

            with self.subTest(case=case), patch.object(b, "inspect_apk", inspect), self.assertRaises(ValueError):
                b.publish(self.folder, VERSION, 2, True, token=token,
                          release=(apk, dict(apk_sha256=hashlib.sha256(apk).hexdigest())))
            self.assertFalse(b.status(self.folder, token)["held"])
            self.assertEqual(b.read_index(self.folder), [])

    def test_ci_upgrade_checks_installed_manifest(self):
        manifest = f"package: name='{b.APP}' versionCode='10203' versionName='{VERSION}'"
        for bad in ("", manifest.replace(b.APP, "other"), manifest + "\napplication-debuggable",
                    manifest.replace(VERSION, "1.2.4"), manifest.replace("10203", "10204")):
            with patch.object(mp, "android_tools", return_value=self.root), patch.object(mp, "output", return_value=bad), \
                    self.assertRaises(ValueError):
                mp.check_upgrade("old.apk", VERSION)

    def test_ci_release_held_cli_and_install(self):
        args, responses, apk = self.ci_fixture()
        token = b.secrets.token_hex(32)
        config = dict(version=VERSION, identifier=b.APP, ios=dict(distribution="unsigned"))

        def invoke(*options):
            with patch.object(b.sys, "stdin", io.StringIO(token + "\n")), \
                    patch.object(b.sys, "argv", ["build-test.sh", *options, "--ci-release", *args]), \
                    patch.object(Path, "home", return_value=self.root), \
                    patch.object(b, "storage", return_value=self.folder.parent), \
                    patch.object(Path, "read_bytes", return_value=json.dumps(config).encode()):
                return b.main()

        with patch.object(b, "github_api", side_effect=responses) as api, patch.object(b, "inspect_ipa"), \
                patch.object(b, "inspect_apk", return_value=mp.RELEASE_CERT_SHA256) as inspect, \
                patch.object(ai, "adb") as adb:
            for options in ((b.DEVICE, "--hold", "--token-stdin"), (b.ANDROID, "--hold"), (b.ANDROID, "--status")):
                with self.assertRaises(ValueError):
                    invoke(*options)
            api.assert_not_called()
            info = invoke(b.ANDROID, "--hold", "--token-stdin")
            self.assertFalse(inspect.call_args.kwargs["debug"])
            adb.assert_not_called()
        self.assertTrue(info["held"])
        self.assertNotIn(token, json.dumps(info))
        self.assertEqual(info["type"], "ci-release")
        self.assertEqual(info["ci"]["commit"], args[1])
        self.assertEqual(Path(info["paths"][0]).read_bytes(), apk)
        self.assertEqual(b.status(self.folder, token)["id"], info["id"])
        for case in ("no-base", "wrong-cert", "wrong-installed", "downgrade", "same", "upgrade", "bad-readback"):
            sent = []
            def installed(transport, path):
                if case == "no-base":
                    return False
                path.write_bytes(apk if sent and case != "bad-readback" else b"old")
                return True
            def send(*cmd, payload=None):
                self.assertEqual(cmd[2:], ("shell", "-T", "pm", "install", "-r", "-S", str(len(apk))))
                sent.append(payload)
                return "Success"
            old = {"downgrade": 10204, "upgrade": 10202}.get(case, 10203)
            manifest = f"package: name='{b.APP}' versionCode='{old}' versionName='1.2.3'"
            cert = mp.RELEASE_CERT_SHA256
            with self.subTest(case=case), patch.object(ai, "installed", installed), patch.object(ai, "adb", send), \
                    patch.object(ai, "select_device", return_value=("-t", "7")), \
                    patch.object(ai, "inspect_apk", return_value="b"*64 if case == "wrong-cert" else cert) as inspect, \
                    patch.object(ai, "certificate", return_value="b"*64 if case == "wrong-installed" else cert), \
                    patch.object(mp, "android_tools", return_value=self.root), patch.object(mp, "output", return_value=manifest):
                install = (self.folder, info["id"], "install", token, None, None)
                if case in ("same", "upgrade"):
                    self.assertEqual(b.device_action(*install)["installation"], "verified")
                else:
                    with self.assertRaises(ValueError):
                        b.device_action(*install)
                self.assertFalse(inspect.call_args.kwargs["debug"])
                self.assertEqual(sent, [apk] if case in ("same", "upgrade", "bad-readback") else [])
                self.assertIsNone(b.status(self.folder)["host_install"])
        self.assertTrue(b.change_hold(self.folder, info["id"], False, token)["released"])

    def test_device_selection(self):
        for lines, message in (("", "没有连接"), ("a offline", "离线"),
                               ("a unauthorized", "未授权"), ("a device\nb offline", "多台"),
                               ("a device", "transport_id"), ("a device\nb device", "多台")):
            with patch.object(ai, "adb", return_value="List of devices attached\n" + lines), \
                    self.assertRaisesRegex(ValueError, message):
                ai.select_device(None)
        devices = "List of devices attached\na device transport_id:1\nb device transport_id:7"
        for response in (["a"], ["b", "1"], ["b", "", "x86_64"]):
            with patch.object(ai, "adb", side_effect=[devices, *response]), self.assertRaises(ValueError):
                ai.select_device("b")
        with patch.object(ai, "adb", side_effect=[devices, "b", "", "arm64-v8a,armeabi-v7a"]):
            self.assertEqual(ai.select_device("b"), ("-t", "7"))

    def test_adb_errors_are_redacted(self):
        for message in ("private-id", "INSTALL_FAILED_UPDATE_INCOMPATIBLE private-id"):
            with patch("subprocess.run", return_value=subprocess.CompletedProcess([], 1, "", message)), \
                    self.assertRaises(ValueError) as error:
                ai.adb("devices", "-l")
            self.assertNotIn("private-id", str(error.exception))

    def test_verified_install_and_safe_failures(self):
        x = self.run_build(True)
        self.run_build()  # A newer package must never replace the pinned one.
        path = Path(x["paths"][0])
        for case in ("signature", "failure", "disconnected", "wrong-build", "success"):
            attempts = []

            def adb(*args, payload=None):
                self.assertEqual(args[:2], ("-t", "5"))
                if payload is not None:
                    self.assertEqual(args[2:], ("shell", "-T", "pm", "install", "-r", "-S", str(len(payload))))
                    self.assertEqual(payload, path.read_bytes())
                    attempts.append(args)
                    return "Failure" if case == "failure" else "Success"
                if args[2] == "shell":
                    return "package:/data/app/~~a==/test==/base.apk=" + b.APP
                if args[2] == "pull":
                    if attempts and case == "disconnected":
                        raise ValueError("disconnected")
                    Path(args[4]).write_bytes(path.read_bytes() if attempts and case == "success" else b"old")
                    return ""
                self.fail("unexpected adb command")

            with self.subTest(case=case), patch.object(ai, "adb", adb), \
                    patch.object(ai, "select_device", return_value=("-t", "5")), \
                    patch.object(ai, "inspect_apk", return_value="a"), \
                    patch.object(ai, "certificate", return_value="b" if case == "signature" else "a"):
                args = (self.folder, x["id"], "install", x["hold_token"], None, None)
                if case == "success":
                    result = b.device_action(*args)
                    self.assertEqual(result["sha256"], x["artifacts"][0]["sha256"])
                    self.assertEqual(result["installation"], "verified")
                else:
                    with self.assertRaises(ValueError):
                        b.device_action(*args)
                self.assertEqual(len(attempts), int(case != "signature"))
                self.assertIsNone(b.status(self.folder)["host_install"])
                self.assertTrue(b.read_index(self.folder)[1]["held"])

    def test_adb_install_timeout_keeps_reservation_until_device_checked(self):
        key, token = self.prepare_install()
        def timeout(booking, *_):
            ai.adb("-t", "7", "shell", "-T", "pm", "install", "-r", "-S", "3", payload=b"apk")

        with patch.object(ai, "install", timeout), \
                patch.object(subprocess, "run", side_effect=subprocess.TimeoutExpired(["adb", "private-id"], 180)), \
                self.assertRaisesRegex(ValueError, "超时") as err:
            b.device_action(self.folder, key, "install", token, None, None)
        self.assertNotIn("private-id", str(err.exception))
        owner = b.status(self.folder)["host_install"]
        self.assertIsNotNone(owner)
        self.assertTrue(owner["matched"])
        with self.assertRaises(ValueError):
            b.change_hold(self.folder, key, False, token)
        b.device_action(self.folder, key, "end", token, owner["session"], None)
        self.assertIsNone(b.status(self.folder)["host_install"])

    def test_adb_handoff_uses_original_bytes_after_path_swap(self):
        first, other = self.run_build(True), self.run_build(True)
        apk = Path(first["paths"][0])
        original = apk.read_bytes()
        alternate = Path(other["paths"][0]).read_bytes()
        self.assertNotEqual(original, alternate)
        received = []

        def send(cmd, *, input, **kwargs):
            self.assertEqual(cmd, ["adb", "-t", "5", "shell", "-T", "pm", "install", "-r",
                                   "-S", str(len(original))])
            self.assertFalse(kwargs["text"])
            replacement = self.root / "another.apk"
            replacement.write_bytes(alternate)
            replacement.replace(apk)
            received.append(input)
            return subprocess.CompletedProcess(cmd, 0, b"Success", b"")

        def inspect(copy, version):
            self.assertNotEqual(copy, apk)
            self.assertEqual(copy.read_bytes(), original)
            return "signer"

        def readback(transport, dest):
            if not received:
                return False
            dest.write_bytes(received[0])
            return True

        with patch.object(ai, "select_device", return_value=("-t", "5")), \
                patch.object(ai, "installed", readback), patch.object(ai, "inspect_apk", inspect), \
                patch.object(subprocess, "run", send):
            outcome = b.device_action(self.folder, first["id"], "install", first["hold_token"], None, None)
        self.assertEqual(outcome["installation"], "verified")
        self.assertEqual(received, [original])
        self.assertEqual(apk.read_bytes(), alternate)
        self.assertIsNone(b.status(self.folder)["host_install"])
        self.assertTrue(b.find_build(b.read_index(self.folder), first["id"])["held"])

    def test_changed_install_copy_stops_before_device_selection(self):
        first = self.run_build(True)

        def change(copy, version):
            copy.write_bytes(b"replaced")
            return "signer"

        with patch.object(ai, "inspect_apk", change), patch.object(ai, "adb") as tool, \
                self.assertRaisesRegex(ValueError, "签名核验期间"):
            b.device_action(self.folder, first["id"], "install", first["hold_token"], None, None)
        tool.assert_not_called()
        self.assertIsNone(b.status(self.folder)["host_install"])

    def test_live_install_blocks_other_worktree_and_early_end(self):
        folder = b.mkdirs(self.root, "another-worktree", b.ANDROID)
        a = self.run_build(True)
        peer = b.publish(folder, VERSION, 2, True)

        def competing(booking, *_):
            with self.assertRaises(TimeoutError):
                b.device_action(folder, peer["id"], "install", peer["hold_token"], None, None)
            with self.assertRaises(TimeoutError):
                b.device_action(self.folder, a["id"], "end", a["hold_token"], booking["session"], None)
            with self.assertRaises(ValueError):
                b.change_hold(self.folder, a["id"], False, a["hold_token"])
            raise KeyboardInterrupt

        with patch.object(ai, "install", competing), self.assertRaises(KeyboardInterrupt):
            b.device_action(self.folder, a["id"], "install", a["hold_token"], None, None)
        host = b.status(self.folder)["host_install"]
        self.assertTrue(host["matched"])
        with self.assertRaises(ValueError):
            b.device_action(folder, peer["id"], "install", peer["hold_token"], None, None)
        b.device_action(self.folder, a["id"], "end", a["hold_token"], host["session"], None)

    def test_unsigned_device_cannot_install(self):
        self.folder = b.mkdirs(self.folder.parent, b.DEVICE)
        x = self.run_build(True)
        self.assertEqual(x["installation"], "self-sign-required")
        with patch.object(ai, "install") as install:
            for action in ("begin", "install"):
                with self.assertRaises(ValueError):
                    b.device_action(self.folder, x["id"], action, x["hold_token"], None, None)
            install.assert_not_called()
        self.assertIsNone(b.status(self.folder)["host_install"])

    def test_ios_paths_and_simulator_snapshot(self):
        for target in (b.DEVICE, b.SIM):
            self.folder = b.mkdirs(self.folder.parent, target)

            def run(cmd, env, lock):
                self.assertEqual(cmd[:2], ["sh", "scripts/mygo-ios.sh"])
                self.assertEqual(cmd[2:-2], ["simulator"] if target == b.SIM else [])
                self.assertEqual(cmd[-2], "-o")
                stage = Path(cmd[-1])
                self.assertFalse(stage.is_relative_to(self.folder))
                self.assertEqual(stage.parent.name, target)
                if target == b.SIM:
                    app = b.mkdirs(stage, target, "Xiaomu.app")
                    (app / "Xiaomu").write_bytes(b"sim")
                else:
                    ipa = b.mkdirs(stage, target) / f"xiaomu-{VERSION}.ipa"
                    ipa.write_bytes(b"ipa")
                    (ipa.parent / "SHA256SUMS").write_text(f"{b.file_hash(ipa)}  {ipa.name}\n")

            with patch.object(b, "build", real_build), patch.object(b, "run_build", run), \
                    patch.object(Path, "home", return_value=self.root), patch.object(b, "inspect_ipa"), \
                    patch.object(b, "inspect_simulator"), patch.object(b, "simulator_arch", return_value="arm64"):
                x = self.run_build(True)
                path = Path(x["paths"][0])
                self.assertEqual(path.is_dir(), target == b.SIM)
                self.assertTrue((self.folder / x["id"] / "SHA256SUMS").is_file())
                b.change_hold(self.folder, x["id"], False, x["hold_token"])
                if target == b.SIM:
                    (path / ".private").write_text("keep")
                    with self.assertRaises(ValueError):
                        b.change_hold(self.folder, x["id"], True)

    def test_apk_rejects_wrong_package_version_abi_and_native_binary(self):
        apk = self.root / "test.apk"
        manifest = f"package: name='{b.APP}' versionCode='10203' versionName='{VERSION}'\nnative-code: 'arm64-v8a'"
        with patch.object(mp, "android_tools", return_value=self.root):
            for value in (manifest.replace(b.APP, "other"), manifest.replace(VERSION, "0"),
                          manifest + " 'x86_64'"):
                with patch.object(mp, "output", return_value=value), self.assertRaises(ValueError):
                    mp.inspect_apk(apk, VERSION)
            with zipfile.ZipFile(apk, "w") as z:
                for name in ("libmygoapp.so", "libmpv.so", "libmpv_bridge.so"):
                    z.writestr("lib/arm64-v8a/" + name, b"not ELF")
            with patch.object(mp, "output", return_value=manifest), self.assertRaisesRegex(ValueError, "架构"):
                mp.inspect_apk(apk, VERSION)

    def test_signing_type_guard(self):
        with patch.object(mp, "android_tools", return_value=self.root):
            for dn, debug in (("Android Debug", True), ("Production", False)):
                report = f"Signer #1 certificate DN: CN={dn}\nSigner #1 certificate SHA-256 digest: " + "a"*64
                with patch.object(mp, "output", return_value=report):
                    self.assertEqual(mp.certificate("test.apk", debug), "a"*64)
                    with self.assertRaises(ValueError):
                        mp.certificate("test.apk", not debug)

    def test_lock_inherited_after_parent_exits(self):
        path = self.root / "child.lock"
        with b.locked(path) as fd:
            proc = subprocess.Popen(["sh", "-c", "read line"], stdin=subprocess.PIPE, pass_fds=(fd,))
        try:
            with self.assertRaises(TimeoutError), b.locked(path, timeout=0):
                self.fail()
        finally:
            proc.communicate(b"done\n", timeout=5)
        with b.locked(path, timeout=0):
            pass

    def test_external_build_routing(self):
        def simulate(command, env, lock):
            self.assertEqual(command[2:6], ["build", "-platform", "android/arm64", "-o"])
            self.assertEqual(command[-1].parent, self.folder.parent / ".native" / b.ANDROID)
            self.assertEqual(env["XIAOMU_LOCAL_TMP"], str(self.root / "DevCache/android" / b.PROJECT))
            self.assertEqual(env.get("GOCACHE"), os.environ.get("GOCACHE"))
            folder = b.mkdirs(command[-1], "android")
            (folder / f"xiaomu-{VERSION}.apk").write_bytes(b"fixture")

        with patch.object(b, "build", real_build), patch.object(b, "run_build", simulate), \
                patch.object(b, "inspect_apk"), patch.object(b, "volume"):
            x = b.publish(self.folder, VERSION, 2, False, self.root)
            self.assertTrue(Path(x["paths"][0]).is_file())
            self.assertEqual(b.status(self.folder)["latest"], x["id"])

    def test_wrong_ipa_or_signature_files(self):
        ipa = self.root / "test.ipa"
        prefix = "Payload/Xiaomu.app/"
        for identifier, signed in ((b.APP, True), ("other", False), (b.APP, False)):
            with zipfile.ZipFile(ipa, "w") as z:
                z.writestr(prefix + "Info.plist", plistlib.dumps(dict(CFBundleIdentifier=identifier,
                           CFBundleShortVersionString=VERSION, CFBundleExecutable="Xiaomu")))
                for name in ("Xiaomu", "Frameworks/Libmpv.framework/Libmpv", "Frameworks/Mobilempv.framework/Mobilempv"):
                    z.writestr(prefix + name, b"fixture")
                if signed:
                    z.writestr(prefix + "_CodeSignature/CodeResources", b"fixture")
            if signed or identifier != b.APP:
                with self.assertRaises(ValueError):
                    mp.inspect_ipa(ipa, VERSION)
            else:
                mp.inspect_ipa(ipa, VERSION)
