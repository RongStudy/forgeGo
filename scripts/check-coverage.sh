#!/bin/sh
# Keep statement coverage floors for the critical packages measured in CI.
set -eu
cd "$(dirname "$0")/.."

temp=$(mktemp -d "${TMPDIR:-/tmp}/forge-coverage.XXXXXXXX")
trap 'rm -f "$temp/default.out" "$temp/dev.out"; rmdir "$temp"' EXIT
module=$(go list -m)

go test -count=1 -tags= -coverprofile="$temp/default.out" \
  ./forge ./forge/modules/gin ./forge/modules/httpclient \
  ./toolkit/config ./toolkit/httpclient ./toolkit/httpclient/resilience
go test -count=1 -tags=dev -coverprofile="$temp/dev.out" ./forge/dev

check_coverage() {
  profile=$1
  package=$module/$2
  minimum=$3
  awk -v package="$package" -v minimum="$minimum" '
    NR > 1 {
      path = $1
      sub("/[^/]+$", "", path)
      if (path == package) {
        statements += $2
        if ($3 > 0) covered += $2
      }
    }
    END {
      if (statements == 0) {
        printf "%s: missing statement coverage\n", package
        exit 1
      }
      coverage = 100 * covered / statements
      printf "%s: %.2f%% (minimum %g%%)\n", package, coverage, minimum
      if (coverage < minimum) exit 1
    }
  ' "$profile"
}

check_coverage "$temp/default.out" forge 75
check_coverage "$temp/default.out" forge/modules/gin 80
check_coverage "$temp/default.out" forge/modules/httpclient 60
check_coverage "$temp/default.out" toolkit/config 77
check_coverage "$temp/default.out" toolkit/httpclient 70
check_coverage "$temp/default.out" toolkit/httpclient/resilience 72

# kqueue platforms exercise extra reconciliation code that Linux does not run.
case $(go env GOOS) in
  darwin) watcher_minimum=76 ;;
  *) watcher_minimum=63 ;;
esac
check_coverage "$temp/dev.out" forge/dev "$watcher_minimum"
