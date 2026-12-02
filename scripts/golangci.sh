#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
formatter=golangci-lint
if [ -n "${GOLANGCI_LINT:-}" ]; then
  formatter=$GOLANGCI_LINT
elif [ -x "$root/bin/golangci-lint" ]; then
  formatter=$root/bin/golangci-lint
fi

required=2.15.0
if ! command -v "$formatter" >/dev/null 2>&1 || [ "$("$formatter" version --short)" != "$required" ]; then
  printf 'Install golangci-lint v%s on PATH or in bin/golangci-lint.\n' "$required" >&2
  exit 1
fi

command=$1
shift
exec "$formatter" "$command" --config .golangci.yml "$@"
