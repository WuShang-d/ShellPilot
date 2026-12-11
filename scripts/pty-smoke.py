#!/usr/bin/env python3
"""End-to-end smoke test for the Zsh adapter, driven through a real PTY.

This checks the one thing unit tests cannot: that an inline suggestion actually
appears on the terminal and that accepting it edits the buffer — because that
behavior lives in zle, not in Go.

Usage:
    python3 scripts/pty-smoke.py --bin ./bin/shellpilot --daemon ./bin/shellpilotd \
        --adapter adapter/zsh/shellpilot.zsh

It starts shellpilotd on a temp socket, starts an interactive zsh with the
adapter sourced and no user rc, then verifies pause rendering, burst debounce, acceptance, feedback retry across
a daemon outage, recent-command/exit context, and zero-width RPROMPT behavior.

Exit code 0 means all checks passed. This is a diagnostic tool, not part of the
Go test suite (it needs a real interactive zsh and a pty).
"""
import argparse
import json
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

        def start_daemon():
            process = subprocess.Popen(
                [args.daemon, "--socket", sock],
                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
            )
            for _ in range(50):
                ping = subprocess.run(
                    [args.bin, "--socket", sock, "--ping"],
                    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
                if ping.returncode == 0:
                    break
                time.sleep(0.05)
            return process

        daemon = start_daemon()

        # Wrap the client so the test can count invocations and inspect the
        # shell adapter's context/outcome flags without changing the real client.
        calls = os.path.join(work, "client-calls.jsonl")
        wrapper = os.path.join(work, "shellpilot-client")
        with open(wrapper, "w") as f:
            f.write(f"#!{sys.executable}\n")
            f.write("import json, os, sys\n")
            f.write(f"log = {calls!r}\n")
            f.write(f"binary = {os.path.abspath(args.bin)!r}\n")
            f.write("with open(log, 'a') as out:\n")
            f.write("    out.write(json.dumps(sys.argv[1:]) + '\\n')\n")
            f.write("os.execv(binary, [binary] + sys.argv[1:])\n")
        os.chmod(wrapper, 0o700)

        zdot = os.path.join(work, "zdot")
        os.mkdir(zdot)
        with open(os.path.join(zdot, ".zshrc"), "w") as f:
            f.write(
                f'export SHELLPILOT_BIN="{wrapper}"\n'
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

        # Execute the accepted command. First attempt to report its accepted
        # outcome while the daemon is down, then restart and retry. The adapter
        # must retain the outcome until it receives the shell-wire ack.
        os.write(fd, b"\n")
        read_for(fd, 1.0)
        daemon.terminate()
        daemon.wait(timeout=3)
        os.write(fd, b"git")
        read_for(fd, 1.0)
        os.write(fd, b"\x15")
        read_for(fd, 0.2)

        daemon = start_daemon()
        os.write(fd, b"git")
        read_for(fd, 1.2)
        os.write(fd, b"\x15")
        read_for(fd, 0.2)

        # A failed command must be captured before precmd runs anything that
        # would overwrite $?. The following request should report exit=1.
        os.write(fd, b"false\n")
        read_for(fd, 0.8)
        os.write(fd, b"git")
        read_for(fd, 1.2)
        os.write(fd, b"\x15")
        read_for(fd, 0.2)

        # Fill the right prompt so no column remains for POSTDISPLAY. The
        # candidate may be generated, but it must not render or become
        # acceptable/feedback-visible.
        os.write(fd, ("RPROMPT='" + "R" * 80 + "'\n").encode())
        read_for(fd, 0.8)
        os.write(fd, b"git")
        invisible = read_for(fd, 1.2)
        checks.append(("zero-width suggestion is not rendered", b"status" not in invisible))
        os.write(fd, b"\x06")
        after_invisible_accept = read_for(fd, 0.3)
        checks.append(("zero-width suggestion cannot be accepted",
                       b"git status" not in after_invisible_accept))
        os.write(fd, b"\x15")
        read_for(fd, 0.2)
        os.write(fd, b"exit\n")
        read_for(fd, 0.5)
        try:
            os.waitpid(pid, 0)
        except ChildProcessError:
            pass

        with open(calls) as f:
            client_calls = [json.loads(line) for line in f]
        checks.append(("six typing bursts produce six client calls", len(client_calls) == 6))
        if len(client_calls) >= 6:
            failed_delivery = client_calls[2]
            retried_delivery = client_calls[3]
            def outcome(call):
                return call[call.index("--previous-outcome") + 1] if "--previous-outcome" in call else ""
            def previous_id(call):
                return call[call.index("--previous-id") + 1] if "--previous-id" in call else ""
            checks.append(("accepted feedback survives daemon outage",
                           outcome(failed_delivery) == "accepted"
                           and outcome(retried_delivery) == "accepted"
                           and previous_id(failed_delivery) == previous_id(retried_delivery)))
            recent_values = [retried_delivery[i + 1] for i, value in enumerate(retried_delivery[:-1])
                             if value == "--recent"]
            checks.append(("next successful request carries recent command",
                           "git status" in recent_values))

            after_failure = client_calls[4]
            checks.append(("precmd preserves failed exit status",
                           after_failure[after_failure.index("--last") + 1] == "false"
                           and after_failure[after_failure.index("--exit") + 1] == "1"))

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