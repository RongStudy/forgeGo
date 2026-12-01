#!/bin/sh
# Exercise the copied business template with make dev and optional make dev-air.
set -eu
cd "$(dirname "$0")/.."
root=$(pwd)
temp=$(mktemp -d "${TMPDIR:-/tmp}/forge-air.XXXXXXXX")
python3 - "$root" "$temp" "${1:-dev}" <<'PY'
import os
from pathlib import Path
import queue
import re
import shutil
import signal
import subprocess
import sys
import threading
import time
import urllib.request

source, work = map(Path, sys.argv[1:3])
target = sys.argv[3]
assert target in ("dev", "dev-air")
try:
    app = source / "examples" / "web-only"
    for name in ("cmd", "configs"):
        shutil.copytree(app / name, work / name)
    for name in (".air.toml", "Makefile"):
        shutil.copyfile(app / name, work / name)
    (work / "go.mod").write_text('module example.com/forge-quickstart\n\n'
                                'go 1.26.0\n\ntoolchain go1.26.11\n\n'
                                'require github.com/RongStudy/forgeGo v0.0.0\n\n'
                                f'replace github.com/RongStudy/forgeGo => "{source}"\n')
    env = dict(os.environ, FORGE_ENV="development", GIN_MODE="debug",
               FORGE_SERVER_ADDR="127.0.0.1:0")
    for k in ("FORGE_CONFIG_DIR", "FORGE_LOGGER_OUTPUT", "FORGE_LOGGER_FILENAME", "FORGE_LOGGER_MIN_LEVEL"):
        env.pop(k, None)
    subprocess.run(["go", "mod", "tidy"], cwd=work, env=env, check=True, timeout=60)
    messages = queue.Queue()
    tail = []
    proc = subprocess.Popen(["make", target],
                            cwd=work, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                            text=True, start_new_session=True)
    def read():
        for line in proc.stdout:
            messages.put(line)
        messages.put(None)
    threading.Thread(target=read, daemon=True).start()
    def await_line(pattern, timeout=30):
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            try:
                line = messages.get(timeout=max(.01, deadline - time.monotonic()))
            except queue.Empty:
                break
            if line is None:
                break
            tail.append(line.rstrip())
            if match := re.search(pattern, line):
                return match
        raise RuntimeError(f"expected {pattern!r}:\n" + "\n".join(tail[-35:]))
    def check(addr, marker="forge-web"):
        with urllib.request.urlopen("http://" + addr + "/", timeout=5) as response:
            assert marker in response.read().decode()
    try:
        started = r'HTTP listener started.*"addr"\s*:\s*"(127\.0\.0\.1:\d+)"'
        addr = await_line(started, timeout=90)[1]
        check(addr)
        file = work / "configs" / "development" / "logger.toml"
        tmp = file.with_suffix(".tmp")
        tmp.write_text('[logger]\nformat="console"\nmin_level="trace"\n')
        tmp.replace(file)
        await_line("configuration reloaded")
        check(addr)
        controller = work / "cmd" / "server" / "controller.go"
        good = controller.read_text()
        rebuilt = good.replace('ctx.App().Settings().Name}', 'ctx.App().Settings().Name + "-rebuilt"}')
        assert rebuilt != good, "controller source marker not found"
        if target == "dev":
            controller.write_text(good + "\nnot Go code\n")
            await_line("Error while building")
            check(addr)
        controller.write_text(rebuilt)
        next_addr = await_line(started)[1]
        check(next_addr, "forge-web-rebuilt")
        print(f"PASS: copied business module; make {target} reloads Go, TOML reloads in the same process")
        if target == "dev":
            print("PASS: compiler failure preserved the running process")
    finally:
        if proc.poll() is None:
            os.killpg(proc.pid, signal.SIGINT)
        try:
            proc.wait(timeout=20)
        except subprocess.TimeoutExpired:
            os.killpg(proc.pid, signal.SIGKILL)
            proc.wait()
finally:
    shutil.rmtree(work)
PY
