#!/bin/sh
# Stage license texts for the exact production dependency graph.
set -eu
stage=$1
target=$2
mkdir -p "$stage/licenses"
cp LICENSE "$stage/LICENSE"
goroot=$(go env GOROOT)
cp "$goroot/LICENSE" "$stage/licenses/Go-LICENSE"
cp "$goroot/PATENTS" "$stage/licenses/Go-PATENTS"

# Read module directories from package selection under the same target and
# build constraints as the staged binary, not from all go.mod requirements.
go list -mod=readonly -tags= -deps -f '{{.ImportPath}}{{with .Module}}{{if not .Main}}{{"\t"}}{{.Path}}{{"\t"}}{{.Dir}}{{end}}{{end}}' "$target" > "$stage/package-paths"
cut -f 2- -s "$stage/package-paths" | LC_ALL=C sort -u > "$stage/module-paths"
go version -m "$stage/server" > "$stage/binary-buildinfo"
awk '$1 == "dep" { print $2 }' "$stage/binary-buildinfo" > "$stage/binary-modules"
LC_ALL=C sort -u "$stage/binary-modules" -o "$stage/binary-modules"
awk 'NF { print $1 }' "$stage/module-paths" > "$stage/selected-modules"
LC_ALL=C sort -u "$stage/selected-modules" -o "$stage/selected-modules"
if ! cmp -s "$stage/binary-modules" "$stage/selected-modules"; then
  echo 'Cannot match the production binary modules to their license sources' >&2
  exit 1
fi

tab=$(printf '\t')
while IFS="$tab" read -r module dir; do
  [ -n "$module" ] || continue
  dest="$stage/licenses/$module"
  mkdir -p "$dest"
  found=0
  for notice in "$dir"/LICENSE* "$dir"/LICENCE* "$dir"/COPYING* "$dir"/COPYRIGHT* "$dir"/NOTICE* "$dir"/PATENTS* "$dir"/UNLICENSE* "$dir"/THIRD-PARTY* "$dir"/THIRD_PARTY*; do
    [ -f "$notice" ] || continue
    cp "$notice" "$dest/"
    chmod 0644 "$dest/$(basename "$notice")"
    found=1
  done
  if [ "$found" -ne 1 ]; then
    echo "No license or notice found for production module $module" >&2
    exit 1
  fi
  # promhttp uses BSD-licensed gddo code bundled inside client_golang.
  # Its license is separate from the module-level LICENSE and NOTICE.
  if [ "$module" = github.com/prometheus/client_golang ] &&
     grep -q '^github\.com/prometheus/client_golang/internal/github\.com/golang/gddo/' "$stage/package-paths"; then
    mkdir -p "$dest/internal/github.com/golang/gddo"
    cp "$dir/internal/github.com/golang/gddo/LICENSE" "$dest/internal/github.com/golang/gddo/LICENSE"
  fi
done < "$stage/module-paths"
rm "$stage/package-paths" "$stage/module-paths" "$stage/binary-buildinfo" "$stage/binary-modules" "$stage/selected-modules"
find "$stage/licenses" -type d -exec chmod 0755 {} +
find "$stage/licenses" -type f -exec chmod 0644 {} +
chmod 0644 "$stage/LICENSE"
