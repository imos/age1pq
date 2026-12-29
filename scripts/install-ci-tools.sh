#!/bin/sh
# Installs pinned tools for CI on linux/amd64 into DIR and prints the bin
# directories to add to PATH, one per line.
#
#   scripts/install-ci-tools.sh DIR [interop]
#
# Always: TinyGo and binaryen (wasm-opt), used to build the web page.
# With "interop": also age and rage, used by the interoperability test.
set -eu
dir=${1:?usage: scripts/install-ci-tools.sh DIR [interop]}
mkdir -p "$dir"
cd "$dir"

fetch() { # url sha256
	name=${1##*/}
	curl -fsSLo "$name" "$1"
	echo "$2  $name" | sha256sum -c - >&2
	tar xzf "$name"
}

fetch https://github.com/tinygo-org/tinygo/releases/download/v0.45.0/tinygo0.45.0.linux-amd64.tar.gz \
	a8557e525b8b125b02ca52b6ece5ec3bd9bda8e6d9a04321a3b3a9c5c82bc8a8
fetch https://github.com/WebAssembly/binaryen/releases/download/version_134.a/binaryen-version_134.a-x86_64-linux.tar.gz \
	1d36402f83ccef82f7d53ed5cc4a1f55b73b4e9e141e469397cdcdc33d46f6dd
echo "$dir/tinygo/bin"
echo "$dir/binaryen-version_134.a/bin"

if [ "${2:-}" = interop ]; then
	fetch https://github.com/FiloSottile/age/releases/download/v1.4.0/age-v1.4.0-linux-amd64.tar.gz \
		63d2f666efd5456eff86c956449ecb322f2b6eb6c5a5af4714ebb318650867cd
	fetch https://github.com/str4d/rage/releases/download/v0.13.0/rage-v0.13.0-x86_64-linux.tar.gz \
		b1b17f1be957953f92540527cbf1deca282a58cba780221d5762483580d4a7af
	echo "$dir/age"
	echo "$dir/rage"
fi
