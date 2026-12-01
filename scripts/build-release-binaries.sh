#!/usr/bin/env bash
set -euo pipefail

if [[ "$#" != 1 ]]; then
  echo "Usage: $0 v<version>" >&2
  exit 2
fi
version="$1"
if [[ ! "$version" =~ ^v[0-9]+[.][0-9]+[.][0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "Expected a release version such as v0.7.0 or v0.7.0-rc.1" >&2
  exit 2
fi
cd "$(dirname "$0")/.."
mkdir -p dist
staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT

for arch in amd64 arm64; do
  name="lightstack-$version-linux-$arch"
  binary="dist/$name"
  env CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath \
    -ldflags "-s -w -X main.Version=$version" -o "$binary" ./cmd/lightstack
  env CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath \
    -ldflags "-s -w" -o "dist/lightstack-migrate-$version-linux-$arch" ./cmd/lightstack-migrate

  info="$(go version -m "$binary")"
  grep -F "GOOS=linux" <<< "$info" >/dev/null
  grep -F "GOARCH=$arch" <<< "$info" >/dev/null
  if [[ "$(go env GOHOSTOS)/$(go env GOHOSTARCH)" == "linux/$arch" ]]; then
    test "$("./$binary" --version)" = "$version"
  fi

  bundle="$staging/$name"
  mkdir -p "$bundle/config"
  cp "$binary" "$bundle/lightstack"
  cp "dist/lightstack-migrate-$version-linux-$arch" "$bundle/lightstack-migrate"
  cp -R migrations "$bundle/migrations"
  cp config/lightstack.yaml "$bundle/config/lightstack.yaml"
  cp docs/BINARY_TESTING.md "$bundle/README.md"
  COPYFILE_DISABLE=1 tar -czf "dist/$name.tar.gz" -C "$staging" "$name"
done

(
  cd dist
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum lightstack-"$version"-linux-* lightstack-migrate-"$version"-linux-*
  else
    shasum -a 256 lightstack-"$version"-linux-* lightstack-migrate-"$version"-linux-*
  fi
) > "dist/checksums-$version.txt"
