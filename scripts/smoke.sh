#!/bin/sh
# Exercise the actual production application and graceful SIGTERM.
set -eu
cd "$(dirname "$0")/.."
temp=$(mktemp -d "${TMPDIR:-/tmp}/forge-smoke.XXXXXXXX")
trap 'rm -f "$temp/server"; rmdir "$temp"' EXIT
go build -tags= -o "$temp/server" ./examples/web-only/cmd/server
python3 - "$temp/server" <<'PY'
import json
import os
import queue
import subprocess
import sys
import threading
import urllib.request

env = dict(os.environ, FORGE_ENV="production", GIN_MODE="release",
           FORGE_SERVER_ADDR="127.0.0.1:0",
           FORGE_CONFIG_DIR="examples/web-only/configs")
for key in ("FORGE_LOGGER_OUTPUT", "FORGE_LOGGER_FILENAME", "FORGE_LOGGER_MIN_LEVEL"):
    env.pop(key, None)
with subprocess.Popen([sys.argv[1]], env=env, stdout=subprocess.PIPE,
                      text=True) as proc:
    lines = queue.Queue()
    def read():
        for line in proc.stdout:
            lines.put(line)
    reader = threading.Thread(target=read, daemon=True)
    reader.start()
    try:
        line = json.loads(lines.get(timeout=15))
        assert line["message"] == "HTTP listener started", line
        root = "http://" + line["addr"]
        for route, key, expected in (("/", "service", "forge-web"),
                                      ("/health/live", "live", True),
                                      ("/health/ready", "ready", True)):
            with urllib.request.urlopen(root + route, timeout=5) as response:
                assert response.status == 200
                assert json.load(response)[key] == expected
        proc.terminate()
        assert proc.wait(timeout=20) == 0, "SIGTERM was not graceful"
        print("PASS: example HTTP routes, health, and actual SIGTERM shutdown")
    finally:
        if proc.poll() is None:
            proc.kill()
        proc.wait()
        reader.join(timeout=2)
PY
