"""Serialize generation of catalogs and native bindings in a worktree."""
import os
from pathlib import Path
import stat
import subprocess
import time
from contextlib import contextmanager


@contextmanager
def locked(path, timeout=1800, *, dir_fd=None):
    import fcntl

    flags = os.O_RDWR | os.O_NOFOLLOW | os.O_NONBLOCK
    try:
        fd = os.open(path, flags | os.O_CREAT, 0o600, dir_fd=dir_fd)
    except FileNotFoundError:
        # On macOS, concurrent O_CREAT calls can report ENOENT to the loser.
        # Only join an existing lock. Never recreate a disappeared one here.
        fd = os.open(path, flags, dir_fd=dir_fd)
    try:
        if not stat.S_ISREG(os.fstat(fd).st_mode):
            raise ValueError("invalid lock file")
        deadline = time.monotonic() + timeout
        while True:
            try:
                fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
                break
            except BlockingIOError:
                if time.monotonic() >= deadline:
                    raise TimeoutError(f"等待构建锁超时 {path}，检查持锁进程，不要删除锁文件")
                time.sleep(0.2)
        current = os.stat(path, dir_fd=dir_fd, follow_symlinks=False)
        if current.st_nlink != 1 or not os.path.samestat(current, os.fstat(fd)):
            raise ValueError("锁文件已变化")
        yield fd
    finally:
        os.close(fd)


@contextmanager
def workspace_lock():
    if os.name != "posix" or not Path(".git").exists():
        yield {}
        return
    git_dir = subprocess.check_output(["git", "rev-parse", "--git-dir"], text=True, timeout=30).strip()
    with locked(Path(git_dir) / "xiaomu.lock") as fd:
        if any(Path(".").glob("mygo_windows_*.syso")):
            raise ValueError("发现已有 MyGo syso，请确认没有构建运行并人工核查残留")
        yield {"pass_fds": (fd,)}


if __name__ == "__main__":
    # Direct dev/build wrappers also generate files in this checkout. Replace
    # the process so the shell and CLI inherit the lock through an interruption.
    import sys

    with workspace_lock() as lock:
        for fd in lock.get("pass_fds", ()):
            os.set_inheritable(fd, True)
        os.environ["XIAOMU_WORKSPACE_LOCKED"] = "1"
        os.execvp("sh", ["sh", *sys.argv[1:]])
