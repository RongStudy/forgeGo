#!/bin/sh
# Build the example application image using the pinned local Go toolchain.
# This does not need a registry base image or stage development configuration.
set -eu
cd "$(dirname "$0")/.."
make check-toolchain
image=${1:-forge-web-example:local}
arch=$(docker version --format '{{.Server.Arch}}')
case "$arch" in amd64|arm64) ;; *) echo 'Example supports linux/amd64 and linux/arm64' >&2; exit 1 ;; esac
stage=$(mktemp -d "${TMPDIR:-/tmp}/forge-image.XXXXXXXX")
cleanup() {
  # stage is a dedicated directory created above with mktemp.
  rm -rf "$stage"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
example=examples/web-only
mkdir -p "$stage/configs/base" "$stage/configs/production"
export CGO_ENABLED=0 GOOS=linux GOARCH="$arch"
go build -mod=readonly -tags= -trimpath -ldflags='-s -w' -o "$stage/server" "./$example/cmd/server"
sh scripts/check-builds.sh "$stage/server"
sh scripts/stage-licenses.sh "$stage" "./$example/cmd/server"
cp "$example/Dockerfile" "$stage/Dockerfile"
cp "$example/configs/base/app.toml" "$example/configs/base/logger.toml" "$example/configs/base/server.toml" "$stage/configs/base/"
cp "$example/configs/production/app.toml" "$example/configs/production/server.toml" "$stage/configs/production/"
chmod 0755 "$stage/configs/base" "$stage/configs/production"
chmod 0644 "$stage"/configs/base/*.toml "$stage"/configs/production/*.toml
docker build --platform "linux/$arch" -t "$image" "$stage"
