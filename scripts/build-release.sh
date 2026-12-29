#!/bin/sh
# Builds all release assets into OUTDIR (default: dist).
#
#   scripts/build-release.sh VERSION [OUTDIR]
#
# Assets: CLI archives for six platforms, the single-file web page built
# with TinyGo (age1pq-VERSION.html), the same page built with the standard Go
# compiler as a fallback (age1pq-VERSION-go.html), the source with vendored
# dependencies, and SHA256SUMS.
#
# Needs TinyGo and binaryen's wasm-opt at the pinned versions below, found in
# PATH or given as TINYGO=... and WASMOPT=....
set -eu
TINYGO_VERSION=0.45.0
WASMOPT_VERSION=134
version=${1:?usage: scripts/build-release.sh VERSION [OUTDIR]}
out=${2:-dist}
case "$version" in *[!A-Za-z0-9._-]*) echo "bad version: $version" >&2; exit 1 ;; esac

tinygo=${TINYGO:-tinygo}
export WASMOPT=${WASMOPT:-wasm-opt}
case "$("$tinygo" version)" in
"tinygo version $TINYGO_VERSION "*) ;;
*) echo "TinyGo $TINYGO_VERSION is required, found: $("$tinygo" version)" >&2; exit 1 ;;
esac
case "$("$WASMOPT" --version)" in
"wasm-opt version $WASMOPT_VERSION" | "wasm-opt version $WASMOPT_VERSION "*) ;;
*) echo "wasm-opt version $WASMOPT_VERSION is required, found: $("$WASMOPT" --version)" >&2; exit 1 ;;
esac

rm -rf "$out"
mkdir -p "$out/tmp"
export CGO_ENABLED=0 GOFLAGS=-mod=vendor
ldflags="-s -w -X main.version=$version"
targets="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64"

for t in $targets; do
	goos=${t%/*}
	goarch=${t#*/}
	ext=
	[ "$goos" = windows ] && ext=.exe
	GOOS=$goos GOARCH=$goarch go build -trimpath -ldflags "$ldflags" \
		-o "$out/tmp/bin-$goos-$goarch/age1pq$ext" ./cmd/age1pq
done
GOOS=js GOARCH=wasm go build -trimpath -ldflags "$ldflags" -o "$out/tmp/age1pq-go.wasm" ./cmd/age1pq-wasm
"$tinygo" build -target wasm -no-debug -opt=z -ldflags "-X main.version=$version" \
	-o "$out/tmp/age1pq-tinygo.wasm" ./cmd/age1pq-wasm

# The web build links the same modules as the CLI (both use internal/core);
# Go cannot read build info from a WebAssembly module, so the CLI is used.
go run ./internal/releasetool licenses -o "$out/tmp/THIRD_PARTY_LICENSES" "$out"/tmp/bin-*/age1pq*
go run ./internal/releasetool web -wasm "$out/tmp/age1pq-tinygo.wasm" \
	-wasm-exec "$("$tinygo" env TINYGOROOT)/targets/wasm_exec.js" \
	-extra-licenses "$(ls third_party/tinygo/* | tr '\n' ',')" \
	-build "TinyGo $TINYGO_VERSION" \
	-licenses "$out/tmp/THIRD_PARTY_LICENSES" -version "$version" -o "$out/age1pq-$version.html"
go run ./internal/releasetool web -wasm "$out/tmp/age1pq-go.wasm" \
	-build "Go $(go env GOVERSION | sed 's/^go//')" \
	-licenses "$out/tmp/THIRD_PARTY_LICENSES" -version "$version" -o "$out/age1pq-$version-go.html"

for t in $targets; do
	goos=${t%/*}
	goarch=${t#*/}
	name=age1pq-$version-$goos-$goarch
	dir=$out/tmp/$name
	mkdir -p "$dir"
	cp "$out"/tmp/bin-$goos-$goarch/age1pq* LICENSE README.md "$out/tmp/THIRD_PARTY_LICENSES" "$dir/"
	if [ "$goos" = windows ]; then
		(cd "$out/tmp" && zip -qr "../$name.zip" "$name")
	else
		tar -C "$out/tmp" -czf "$out/$name.tar.gz" "$name"
	fi
done

git archive --format=tar.gz --prefix="age1pq-$version/" -o "$out/age1pq-$version-source.tar.gz" HEAD
rm -rf "$out/tmp"

cd "$out"
if command -v sha256sum >/dev/null; then
	sha256sum -- * > SHA256SUMS
else
	shasum -a 256 -- * > SHA256SUMS
fi
cat SHA256SUMS
