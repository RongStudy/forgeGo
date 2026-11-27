#!/bin/sh
# Disposable, loopback-only test services. Never used by Forge Runtime.
set -eu
cd "$(dirname "$0")/.."
mysql_id=
redis_id=
cleanup() {
  if [ -n "$mysql_id" ]; then docker rm -f "$mysql_id" >/dev/null 2>&1 || true; fi
  if [ -n "$redis_id" ]; then docker rm -f "$redis_id" >/dev/null 2>&1 || true; fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
mysql_id=$(docker run -d --rm -e MYSQL_ALLOW_EMPTY_PASSWORD=yes -e MYSQL_ROOT_HOST=% -e MYSQL_DATABASE=forge_test -p 127.0.0.1::3306 mysql:8.4)
redis_id=$(docker run -d --rm -p 127.0.0.1::6379 redis:7.4)
ready=0
for attempt in $(seq 1 90); do
  if docker exec "$mysql_id" mysqladmin ping -h127.0.0.1 --silent >/dev/null 2>&1 && docker exec "$redis_id" redis-cli ping >/dev/null 2>&1; then ready=1; break; fi
  sleep 1
done
if [ "$ready" != 1 ]; then echo 'Test services failed to become ready' >&2; exit 1; fi
mysql_port=$(docker port "$mysql_id" 3306/tcp | awk -F: '{print $NF}')
redis_port=$(docker port "$redis_id" 6379/tcp | awk -F: '{print $NF}')
export FORGE_TEST_MYSQL_DSN="root@tcp(127.0.0.1:$mysql_port)/forge_test?parseTime=true"
export FORGE_TEST_REDIS_ADDR="127.0.0.1:$redis_port"
go version
make check
go mod verify
go test -tags= -count=1 -race -v -run 'Test(MySQLIntegration|RedisIntegration|ExampleProfiles|SQLiteExample)$' ./forge/modules/gorm/mysql ./toolkit/redis ./examples/internal/demo ./examples/web-sqlite/cmd/server
echo 'PASS: full matrix plus real MySQL, Redis, and SQLite integration; test services will be removed'
