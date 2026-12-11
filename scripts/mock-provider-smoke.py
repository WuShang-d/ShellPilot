#!/usr/bin/env python3
"""Model round-trip smoke test using a local mock OpenAI-compatible server.

Verifies the full path: shellpilot CLI -> daemon -> predict engine -> provider
-> HTTP -> back, without a real API key or network. It checks three behaviors:

  1. a model reply that extends the input becomes a suffix ("git status" for
     "git st" -> "atus");
  2. the local rule wins for a bare "git" without calling the model;
  3. a model reply that does not extend the input is dropped (silence), not
     spliced onto the cursor.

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
    prompts = []

    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        body = json.loads(self.rfile.read(n))
        MockHandler.prompts.append(body["messages"][-1]["content"])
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
    try:
        srv = HTTPServer(("127.0.0.1", 0), MockHandler)
        port = srv.server_address[1]
        threading.Thread(target=srv.serve_forever, daemon=True).start()

        sock = os.path.join(work, "d.sock")
        cfg = os.path.join(work, "config.toml")
        with open(cfg, "w") as f:
            f.write(
                f'[daemon]\nsocket = "{sock}"\n'
                f'[provider]\ntype = "openai"\n'
                f'base_url = "http://127.0.0.1:{port}/v1"\nmodel = "mock"\n'
            )
        daemon = subprocess.Popen([args.daemon, "--config", cfg],
                                  stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        for _ in range(50):
            if os.path.exists(sock):
                break
            time.sleep(0.05)

        def call(buffer):
            r = subprocess.run(
                [args.bin, "--socket", sock, "--buffer", buffer, "--cwd", "/tmp"],
                capture_output=True, text=True, timeout=20)
            return r.stdout

        checks.append(("model reply extends input -> suffix 'atus'", call("git st") == "atus"))
        before = len(MockHandler.prompts)
        checks.append(("rule answers 'git' without calling model",
                       call("git") == " status" and len(MockHandler.prompts) == before))
        checks.append(("non-extending model reply is dropped", call("ls") == ""))

        daemon.terminate()
        daemon.wait(timeout=3)
        srv.shutdown()
    finally:
        shutil.rmtree(work, ignore_errors=True)

    ok = True
    for name, passed in checks:
        print(f"  [{'PASS' if passed else 'FAIL'}] {name}")
        ok = ok and passed
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())