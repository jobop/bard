#!/usr/bin/env bash
# Build release archives locally or on a Linux Actions runner.
set -euo pipefail
cd "$(dirname "$0")/.."
tag=${1:?usage: bash scripts/release.sh vX.Y.Z OUTPUT_DIR}
out=${2:?provide an empty output directory}
number='(0|[1-9][0-9]*)'
identifier="($number|[0-9]*[A-Za-z-][0-9A-Za-z-]*)"
if ! [[ $tag =~ ^v$number\.$number\.$number(-$identifier(\.$identifier)*)?$ ]]; then
  echo "Expected a version tag such as v1.2.3 or v1.2.3-rc.1" >&2
  exit 1
fi
mkdir -p "$out"
if [[ -n $(ls -A "$out") ]]; then
  echo "Refusing to mix release files in $out" >&2
  exit 1
fi
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
tar -xOzf plugins/bard-otel-0.1.0.tgz package/THIRD_PARTY.txt > "$stage/THIRD_PARTY.txt"
cp deploy/server.yaml.example "$stage/server.yaml"
for os in linux darwin windows; do
  binary=bard
  if [[ $os == windows ]]; then binary=bard.exe; fi
  for arch in amd64 arm64; do
    echo "Building $os/$arch"
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -mod=readonly -trimpath \
      -ldflags="-s -w -X main.version=$tag" -o "$stage/$binary" ./cmd/bard
    if [[ $os == "$(go env GOHOSTOS)" && $arch == "$(go env GOHOSTARCH)" ]]; then
      [[ $("$stage/$binary" version) == "bard $tag" ]]
    fi
    if [[ $os == windows ]]; then
      zip -qj "$out/bard_${tag}_${os}_${arch}.zip" "$stage/$binary" "$stage/server.yaml" "$stage/THIRD_PARTY.txt"
    else
      tar -czf "$out/bard_${tag}_${os}_${arch}.tar.gz" -C "$stage" "$binary" server.yaml THIRD_PARTY.txt
    fi
  done
done
cd "$out"
sha256sum ./*.tar.gz ./*.zip > SHA256SUMS
sha256sum -c SHA256SUMS
