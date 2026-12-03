#!/bin/sh
# Build both application variants and inspect actual imports and symbols.
set -eu

# Used by the Docker staging script on the exact binary it will copy. Build
# info remains present even when symbols are stripped and on cross-builds.
if [ "$#" -ne 0 ]; then
  test "$#" -eq 1
  info=$(go version -m "$1")
  if ! printf '%s\n' "$info" | grep -Eq '[[:space:]]path[[:space:]]+github\.com/RongStudy/forgeGo/examples/web-only/cmd/server$'; then
    echo 'Cannot verify production web-only build info' >&2
    exit 1
  fi
  if printf '%s\n' "$info" | grep -Eq '[[:space:]]dep[[:space:]]+(github\.com/fsnotify/|gorm\.io/|github\.com/go-sql-driver/mysql|github\.com/ncruces/go-sqlite3|github\.com/redis/go-redis/|[^[:space:]]*lumberjack)|[[:space:]]build[[:space:]]+-tags='; then
    echo 'Unexpected build tag or dependency in the staged production binary' >&2
    exit 1
  fi
  exit 0
fi

cd "$(dirname "$0")/.."
temp=$(mktemp -d "${TMPDIR:-/tmp}/forge-build.XXXXXXXX")
trap 'rm -f "$temp/production" "$temp/development" "$temp/prod-deps" "$temp/dev-deps" "$temp/prod-nm" "$temp/dev-nm" "$temp/sql-deps" "$temp/gorm-deps" "$temp/sqlite"; rmdir "$temp"' EXIT
target=./examples/web-only/cmd/server
go list -tags= -deps -f '{{.ImportPath}}' "$target" ./forge/dev > "$temp/prod-deps"
go list -tags=dev -deps -f '{{.ImportPath}}' "$target" > "$temp/dev-deps"
if grep -Eq '(^github\.com/fsnotify/|^gorm\.io/|^github\.com/go-sql-driver/mysql|^github\.com/ncruces/go-sqlite3|^github\.com/redis/go-redis/|lumberjack)' "$temp/prod-deps"; then
  echo 'Unexpected dependency in the production web-only app' >&2
  exit 1
fi
grep -qx 'github.com/fsnotify/fsnotify' "$temp/dev-deps"
gin_deps=$(go list -tags= -deps ./forge/modules/gin)
if printf '%s\n' "$gin_deps" | grep -Eq '^github\.com/prometheus/'; then
  echo 'Unexpected Prometheus dependency in the base Gin module' >&2
  exit 1
fi
go build -tags= -o "$temp/production" "$target"
go build -tags=dev -o "$temp/development" "$target"
go tool nm "$temp/production" > "$temp/prod-nm"
go tool nm "$temp/development" > "$temp/dev-nm"
if grep -Eq 'fsnotify|forge/dev\.\(\*targets\)|forge/dev\.watch' "$temp/prod-nm"; then
  echo 'Unexpected watcher symbols in the production application' >&2
  exit 1
fi
grep -q 'github.com/fsnotify/fsnotify' "$temp/dev-nm"
sh scripts/check-builds.sh "$temp/production"
if sh scripts/check-builds.sh "$temp/development" >/dev/null 2>&1; then
  echo 'The staged-binary audit accepted a dev binary' >&2
  exit 1
fi

go list -tags= -deps -f '{{.ImportPath}}' ./forge ./toolkit/database ./forge/modules/database > "$temp/sql-deps"
go list -tags= -deps -f '{{.ImportPath}}' ./forge/modules/gorm > "$temp/gorm-deps"
drivers='^gorm\.io/driver/|^github\.com/go-sql-driver/mysql|^github\.com/ncruces/go-sqlite3'
if grep -Eq "^gorm\.io/|$drivers" "$temp/sql-deps" || grep -Eq "$drivers" "$temp/gorm-deps"; then
  echo 'Unexpected ORM or database driver in the generic package dependency graph' >&2
  exit 1
fi
CGO_ENABLED=0 go build -tags= -o "$temp/sqlite" ./examples/web-sqlite/cmd/server
sqlite_info=$(go version -m "$temp/sqlite")
printf '%s\n' "$sqlite_info" | grep -Eq '[[:space:]]dep[[:space:]]+github\.com/ncruces/go-sqlite3[[:space:]]'
if printf '%s\n' "$sqlite_info" | grep -Eq '[[:space:]]dep[[:space:]]+(github\.com/go-sql-driver/mysql|gorm\.io/driver/mysql)[[:space:]]'; then
  echo 'SQLite example binary unexpectedly linked MySQL' >&2
  exit 1
fi
echo 'PASS: database driver, Prometheus, and dev watcher isolation verified'
