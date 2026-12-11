#!/usr/bin/env python3
"""Model/context/feedback smoke test using a local OpenAI-compatible server.

Verifies the full path without a real API key or network:
  1. a full model command is reduced to the suffix extending typed input;
  2. recent commands and bounded project markers reach the model as JSON data;
  3. a local rule wins without calling the model;
  4. a non-extending model reply is dropped;
  5. accepted/ignored outcomes produce aggregate-only local stats.

Usage: python3 scripts/mock-provider-smoke.py --bin ./bin/shellpilot --daemon ./bin/shellpilotd
"""
import argparse
import json
import os
import shutil
import subprocess
import sys
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, HTTPServer


class MockHandler(BaseHTTPRequestHandler):
    contexts = []

    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        body = json.loads(self.rfile.read(n))
        MockHandler.contexts.append(json.loads(body["messages"][-1]["content"]))
        out = json.dumps({"choices": [{"message": {"content": "git status"}}]}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(out)))
        self.end_headers()
        self.wfile.write(out)

    def log_message(self, *a):
        pass


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--bin", required=True)
    ap.add_argument("--daemon", required=True)
    args = ap.parse_args()

    work = tempfile.mkdtemp(prefix="shellpilot-mock.")
    checks = []
    daemon = None
    srv = None
    try:
        MockHandler.contexts = []
        srv = HTTPServer(("127.0.0.1", 0), MockHandler)
        port = srv.server_address[1]
        threading.Thread(target=srv.serve_forever, daemon=True).start()

        # This bounded marker must reach the model; its contents must not.
        with open(os.path.join(work, "go.mod"), "w") as f:
            f.write("module smoke\n")

        sock = os.path.join(work, "d.sock")
        feedback = os.path.join(work, "feedback.json")
        cfg = os.path.join(work, "config.toml")
        with open(cfg, "w") as f:
            f.write(
                f'[daemon]\nsocket = "{sock}"\n'
                f'[provider]\ntype = "openai"\n'
                f'base_url = "http://127.0.0.1:{port}/v1"\nmodel = "mock"\n'
                f'include_recent_commands = true\n'
                f'[feedback]\nenabled = true\npath = "{feedback}"\n'
            )
        daemon = subprocess.Popen([args.daemon, "--config", cfg],
                                  stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        for _ in range(50):
            if os.path.exists(sock):
                break
            time.sleep(0.05)

        sequence = 0

        empty_stats = subprocess.run(
            [args.bin, "--config", cfg, "--stats"],
            capture_output=True, text=True, timeout=5, check=True).stdout
        checks.append(("empty feedback reports latency as n/a",
                       "median latency bucket: n/a" in empty_stats))

        def call(buffer, request_id, previous_id="", previous_outcome=""):
            nonlocal sequence
            sequence += 1
            argv = [
                args.bin, "--socket", sock,
                "--id", request_id, "--session", "smoke-session", "--seq", str(sequence),
                "--shell", "zsh", "--buffer", buffer, "--cwd", work,
                "--recent", "git status", "--recent", "go test ./...",
            ]
            if previous_id:
                argv += ["--previous-id", previous_id,
                         "--previous-outcome", previous_outcome]
            r = subprocess.run(argv, capture_output=True, text=True, timeout=20)
            if r.returncode != 0:
                raise RuntimeError(r.stderr)
            return r.stdout

        checks.append(("model reply extends input -> suffix 'atus'",
                       call("git st", "model-1") == "atus"))
        ctx = MockHandler.contexts[-1]
        checks.append(("recent commands and go.mod reach model JSON",
                       ctx.get("recent_commands") == ["git status", "go test ./..."]
                       and ctx.get("project_signals") == ["go.mod"]
                       and ctx.get("typed_prefix") == "git st"))

        before = len(MockHandler.contexts)
        checks.append(("rule answers 'git' without calling model",
                       call("git", "rule-1", "model-1", "accepted") == " status"
                       and len(MockHandler.contexts) == before))
        checks.append(("non-extending model reply is dropped",
                       call("ls", "none-1", "rule-1", "ignored") == ""))

        # Stats must honor the daemon socket in config.toml without a separate
        # --socket override.
        stats = subprocess.run(
            [args.bin, "--config", cfg, "--stats"],
            capture_output=True, text=True, timeout=5, check=True).stdout
        checks.append(("aggregate feedback records one accept and one ignore",
                       "shown: 2 (rule 1, llm 1)" in stats
                       and "accepted: 1" in stats and "ignored: 1" in stats))
        checks.append(("stats use socket from config", "local feedback: enabled" in stats))

        conflict = subprocess.run(
            [args.bin, "--config", cfg, "--ping", "--stats"],
            capture_output=True, text=True, timeout=5)
        checks.append(("ping and stats are rejected together",
                       conflict.returncode == 2 and "mutually exclusive" in conflict.stderr))

        # The persisted aggregate must not contain user context or commands.
        with open(feedback) as f:
            persisted = f.read()
        checks.append(("feedback file contains no command or cwd text",
                       "git status" not in persisted and work not in persisted))
    finally:
        if daemon is not None:
            daemon.terminate()
            try:
                daemon.wait(timeout=3)
            except subprocess.TimeoutExpired:
                daemon.kill()
        if srv is not None:
            srv.shutdown()
        shutil.rmtree(work, ignore_errors=True)

    ok = True
    for name, passed in checks:
        print(f"  [{'PASS' if passed else 'FAIL'}] {name}")
        ok = ok and passed
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
