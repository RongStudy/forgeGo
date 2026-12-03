#!/bin/sh
# Execute the README bootstrap and exercise the copied production application.
set -eu
cd "$(dirname "$0")/.."
temp=$(mktemp -d "${TMPDIR:-/tmp}/forge-smoke.XXXXXXXX")
trap 'rm -rf "$temp"' EXIT
python3 - "$temp" <<'PY'
import json
import os
from pathlib import Path
import queue
import re
import subprocess
import sys
import threading
import urllib.request

work = Path(sys.argv[1]).resolve()
env = dict(os.environ, TMPDIR=str(work), GOWORK="off", GOTOOLCHAIN="local",
           FORGE_ENV="production", GIN_MODE="release", FORGE_SERVER_ADDR="127.0.0.1:0")
for key in ("FORGE_CONFIG_DIR", "FORGE_LOGGER_OUTPUT", "FORGE_LOGGER_FILENAME", "FORGE_LOGGER_MIN_LEVEL"):
    env.pop(key, None)
readme = Path("README.md").read_text(encoding="utf-8")
bootstrap = re.search(r"^```bash\n(forge_src=.+?)^```$", readme, re.MULTILINE | re.DOTALL)
assert bootstrap is not None, "README quickstart command block is missing"
subprocess.run(["sh", "-e", "-c", bootstrap[1]], env=env, check=True, timeout=90)
(app_dir,) = work.glob("forge-hello.*")
with subprocess.Popen(["./server"], cwd=app_dir, env=env, stdout=subprocess.PIPE,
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
        for route, key, expected in (("/", "service", "forge-hello"),
                                      ("/health/live", "live", True),
                                      ("/health/ready", "ready", True)):
            with urllib.request.urlopen(root + route, timeout=5) as response:
                assert response.status == 200
                assert json.load(response)[key] == expected
        with urllib.request.urlopen(root + "/hello", timeout=5) as response:
            assert response.status == 200
            assert response.read() == b"hello"
        proc.terminate()
        assert proc.wait(timeout=20) == 0, "SIGTERM was not graceful"
        print("PASS: README quickstart, copied app tests, configuration preflight, custom route, health, and SIGTERM")
    finally:
        if proc.poll() is None:
            proc.kill()
        proc.wait()
        reader.join(timeout=2)
PY
