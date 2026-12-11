#!/usr/bin/env python3
"""End-to-end smoke test for the Zsh adapter, driven through a real PTY.

This checks the one thing unit tests cannot: that an inline suggestion actually
appears on the terminal and that accepting it edits the buffer — because that
behavior lives in zle, not in Go.

Usage:
    python3 scripts/pty-smoke.py --bin ./bin/shellpilot --daemon ./bin/shellpilotd \
        --adapter adapter/zsh/shellpilot.zsh

It starts shellpilotd on a temp socket, starts an interactive zsh with the
adapter sourced and no user rc, then:
  1. types "git" and pauses, expecting the rule suggestion "status" to appear;
  2. types "git" rapidly then pauses, expecting the same suggestion to converge;
  3. presses Ctrl-F and expects the buffer to become "git status".

Exit code 0 means all checks passed. This is a diagnostic tool, not part of the
Go test suite (it needs a real interactive zsh and a pty).
"""
import argparse
import os
import pty
import re
import select
import shutil
import subprocess
import sys
import tempfile
import time


def strip_ansi(b: bytes) -> str:
    return re.sub(rb"\x1b\[[0-9;?]*[a-zA-Z]", b"", b).decode(errors="replace")


def read_for(fd: int, seconds: float) -> bytes:
    buf = b""
    end = time.time() + seconds
    while time.time() < end:
        r, _, _ = select.select([fd], [], [], 0.05)
        if r:
            try:
                chunk = os.read(fd, 65536)
            except OSError:
                break
            if not chunk:
                break
            buf += chunk
    return buf


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--bin", required=True, help="path to the shellpilot client binary")
    ap.add_argument("--daemon", required=True, help="path to the shellpilotd binary")
    ap.add_argument("--adapter", required=True, help="path to shellpilot.zsh")
    args = ap.parse_args()

    work = tempfile.mkdtemp(prefix="shellpilot-smoke.")
    try:
        sock = os.path.join(work, "daemon.sock")
        zsh_bin = shutil.which("zsh") or "/bin/zsh"

        daemon = subprocess.Popen(
            [args.daemon, "--socket", sock],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        # Wait for the socket.
        for _ in range(50):
            if os.path.exists(sock):
                break
            time.sleep(0.05)

        zdot = os.path.join(work, "zdot")
        os.mkdir(zdot)
        with open(os.path.join(zdot, ".zshrc"), "w") as f:
            f.write(
                f'export SHELLPILOT_BIN="{os.path.abspath(args.bin)}"\n'
                f'export SHELLPILOT_SOCK="{sock}"\n'
                f'source "{os.path.abspath(args.adapter)}"\n'
            )

        pid, fd = pty.fork()
        if pid == 0:
            env = dict(os.environ)
            env["ZDOTDIR"] = zdot
            env["TERM"] = "xterm-256color"
            env["PS1"] = "$ "
            env["SHELLPILOT_SOCK"] = sock
            os.execvpe(zsh_bin, ["zsh", "-i"], env)

        read_for(fd, 1.5)

        checks = []

        # 1. Pause after "git".
        os.write(fd, b"git")
        out = read_for(fd, 1.2)
        checks.append(("pause after 'git' shows 'status'", b"status" in out))
        checks.append(("suggestion is rendered gray", b"\x1b[90m" in out or b"fg=8" in out))
        os.write(fd, b"\x15")  # kill line
        read_for(fd, 0.3)

        # 2. Rapid typing then pause.
        for ch in b"git":
            os.write(fd, bytes([ch]))
            time.sleep(0.08)
        out = read_for(fd, 1.5)
        checks.append(("rapid 'git' then pause converges to 'status'", b"status" in out))

        # 3. Accept with Ctrl-F. After accepting, the edited line must read
        # "git status" (the suggestion " status" appended to "git").
        os.write(fd, b"\x06")
        out = read_for(fd, 0.8)
        checks.append(("Ctrl-F inserts the suggestion", b"git status" in out))
        os.write(fd, b"\x15")
        read_for(fd, 0.2)
        os.write(fd, b"exit\n")
        read_for(fd, 0.5)
        try:
            os.waitpid(pid, 0)
        except ChildProcessError:
            pass

        ok = True
        for name, passed in checks:
            print(f"  [{'PASS' if passed else 'FAIL'}] {name}")
            ok = ok and passed
        return 0 if ok else 1
    finally:
        try:
            daemon.terminate()
            daemon.wait(timeout=2)
        except Exception:
            pass
        shutil.rmtree(work, ignore_errors=True)


if __name__ == "__main__":
    sys.exit(main())