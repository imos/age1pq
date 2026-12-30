# age1pq

age1pq encrypts and decrypts files with post-quantum [age](https://age-encryption.org/) keys:
the hybrid ML-KEM-768 + X25519 recipient type (`age1pq1…` public keys,
`AGE-SECRET-KEY-PQ-1…` secret keys) from the
[age specification](https://github.com/C2SP/C2SP/blob/main/age.md).

It comes in two forms built from the same Go code:

- a command-line tool, as static binaries that need nothing else installed, and
- a web page that runs entirely in the browser (WebAssembly). It is a single
  self-contained HTML file that you can also save and open offline.

The files are ordinary age files. They can be decrypted by
[age](https://github.com/FiloSottile/age) v1.4.0+ and
[rage](https://github.com/str4d/rage) v0.13.0+, and age1pq can decrypt
theirs. age1pq does not implement any cryptography itself: it is a thin wrapper
around the public API of [filippo.io/age](https://pkg.go.dev/filippo.io/age).

If you only need a command-line tool, the official `age` already supports
these keys. age1pq exists mainly for the browser version and to keep a pinned,
self-contained copy of everything needed to decrypt.

## Command line

```
age1pq keygen -o key.txt              # prints the public key to stderr
age1pq keygen -y key.txt              # prints the public key again
age1pq -r age1pq1... -o file.age file # encrypt (or -R recipients.txt, or -i key.txt)
age1pq -a -r age1pq1... file > file.age.txt   # ASCII armored output
age1pq -d -i key.txt -o file file.age # decrypt (armor is detected automatically)
```

The flags `-e`, `-d`, `-r`, `-R`, `-i`, `-o` and `-a` mean the same as in
`age`. Encryption accepts only post-quantum recipients. Decryption also accepts
classic `AGE-SECRET-KEY-1…` keys, so older files can still be read.
Passphrases, SSH keys and plugins are not supported; use `age` for those.
When decryption fails, a file given with `-o` is removed, but anything already
written to standard output cannot be taken back.

### Install

Download the archive for your platform from the releases page, check it
against `SHA256SUMS`, and put `age1pq` somewhere in your `PATH`.

| Platform | Archive |
| --- | --- |
| Linux (kernel 3.2+), x86-64 / ARM64 | `age1pq-VERSION-linux-amd64.tar.gz` / `-linux-arm64.tar.gz` |
| macOS 12+, Intel / Apple silicon | `age1pq-VERSION-darwin-amd64.tar.gz` / `-darwin-arm64.tar.gz` |
| Windows 10+, x86-64 / ARM64 | `age1pq-VERSION-windows-amd64.zip` / `-windows-arm64.zip` |

The binaries are built with `CGO_ENABLED=0`: the Linux ones are static and do
not depend on libc. They are not signed. On macOS, a file downloaded with a
browser is blocked the first time; download it with `curl`, or run
`xattr -d com.apple.quarantine age1pq` once.

## Web page

The web page (in Japanese) is published at <https://imoz.jp/age1pq/> and
attached to each release as `age1pq-VERSION.html`. It can generate keys, and
encrypt and decrypt files and text. Files are processed in a streaming fashion, so large
files work; in Chrome and Edge the result is written directly to a file you
choose, elsewhere it is offered as a download.

The page sets a Content-Security-Policy that forbids all network requests
(`connect-src 'none'`), and loads nothing from other sites.

The page is compiled with [TinyGo](https://tinygo.org/), which makes it
about half the size (about 0.9 MB instead of 1.8 MB). Each release also has
`age1pq-VERSION-go.html`, the same page compiled with the standard Go
compiler, as a fallback: it uses the same Go code and reads and writes the
same files.

## Building

Dependencies are vendored. The CLI needs Go 1.26.12. The web page also needs
TinyGo 0.45.0 and `wasm-opt` from binaryen version_134; the build script
refuses other versions, so that a release can be rebuilt exactly
(`TINYGO=...` and `WASMOPT=...` point to them if they are not in `PATH`).

```
go test ./...
tinygo test -target wasm ./internal/core   # CCTV vectors under TinyGo
scripts/build-release.sh VERSION dist      # all release assets
```

To decrypt old files in the future, any of these is enough: the CLI binaries
and both web pages of a release are self-contained, and the source archive
contains all Go dependencies. The standard Go page needs only Go to rebuild,
so it stays available even if TinyGo can no longer build this code.

Tests include all 147 [CCTV](https://github.com/C2SP/CCTV/tree/main/age)
age test vectors (also under WebAssembly with Node.js:
`PATH="$PATH:$(go env GOROOT)/lib/wasm" GOOS=js GOARCH=wasm go test ./internal/core`),
and, with `AGE1PQ_INTEROP=1` and `age`, `age-keygen`, `rage` and
`rage-keygen` in `PATH`, encryption and decryption across age1pq, age and
rage. `web/e2e/` has a browser test driven by Playwright, and `bench/` a
speed benchmark page; neither runs in CI.

## License

age1pq is released under the [BSD Zero Clause License](LICENSE) (0BSD),
without warranty of any kind. The binaries and the web page also contain Go
and the dependencies listed in `THIRD_PARTY_LICENSES` (BSD-3-Clause), whose
license texts are included with every release asset. The TinyGo page also
contains parts of TinyGo and wasi-libc; their license texts are in
`third_party/tinygo/` and in the page itself.
