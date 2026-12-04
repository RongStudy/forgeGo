#!/bin/sh
# Run and remove exactly one test container from the example image.
set -eu
cd "$(dirname "$0")/.."
test_image="forge-web-smoke:$$"
id=
temp=$(mktemp -d "${TMPDIR:-/tmp}/forge-docker-smoke.XXXXXXXX")
cleanup() {
  code=$?
  if [ "$code" -ne 0 ] && [ -n "$id" ]; then docker logs "$id" >&2 || true; fi
  if [ -n "$id" ]; then docker rm -f "$id" >/dev/null 2>&1 || true; fi
  docker image rm "$test_image" >/dev/null 2>&1 || true
  rm -rf "$temp" # private mktemp directory
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
sh scripts/docker-example.sh "$test_image"
id=$(docker run -d -p 127.0.0.1::8080 "$test_image")
test "$(docker inspect -f '{{.Config.User}}' "$id")" = '65532:65532'
docker cp "$id:/app/LICENSE" "$temp/LICENSE"
docker cp "$id:/app/licenses" "$temp/licenses"
cmp LICENSE "$temp/LICENSE"
test -s "$temp/licenses/Go-LICENSE"
test -s "$temp/licenses/go.uber.org/zap/LICENSE"
test -s "$temp/licenses/go.mongodb.org/mongo-driver/v2/THIRD-PARTY-NOTICES"
prometheus_dir=$(go list -mod=readonly -m -f '{{.Dir}}' github.com/prometheus/client_golang)
gddo_license=internal/github.com/golang/gddo/LICENSE
cmp "$prometheus_dir/$gddo_license" "$temp/licenses/github.com/prometheus/client_golang/$gddo_license"
published=$(docker port "$id" 8080/tcp)
port=$(printf '%s\n' "$published" | awk -F: '{print $NF}')
test -n "$port"
python3 - "$port" <<'PY'
import json
import sys
import time
import urllib.request

root = "http://127.0.0.1:" + sys.argv[1]
for attempt in range(30):
    try:
        with urllib.request.urlopen(root + "/health/ready", timeout=2) as response:
            assert json.load(response)["ready"] is True
        break
    except OSError:
        if attempt == 29:
            raise
        time.sleep(.2)
with urllib.request.urlopen(root + "/", timeout=3) as response:
    assert json.load(response)["service"] == "forge-web"
PY
docker stop -t 20 "$id" >/dev/null
test "$(docker inspect -f '{{.State.ExitCode}}' "$id")" = 0
echo 'PASS: non-root production Docker example, licenses, HTTP readiness and SIGTERM'
