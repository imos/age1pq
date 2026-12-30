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

To try a round trip, start with a file named `file` in a new directory.

```sh
age1pq keygen -o key.txt
age1pq keygen -y -o recipients.txt key.txt
age1pq -R recipients.txt -o file.age file
age1pq -d -i key.txt -o restored file.age
```

You can also pass a public key directly with `-r age1pq1...`, or encrypt to
your own key with `-e -i key.txt`. Add `-a` to produce ASCII armor. Decryption
detects armor automatically.

Use a **new file** for every `-o` output. age1pq refuses to overwrite an
existing file, including the input or a key. Shell redirection (`>`) can
truncate a file before age1pq starts. On Unix, age1pq requests mode `0600`
(owner read/write) for new secret keys and decrypted files.

With `-i`, specify `-e` to encrypt or `-d` to decrypt. Only one input can
come from standard input. If you use `-R -` or `-i -`, supply the data in a
named file. Passphrases, SSH keys and plugins require the official `age` tool.

### Decrypting large files

For a large file, prefer `age1pq -d -i key.txt -o restored file.age`. This
writes directly to a new file in one pass without an extra copy. Wait for a
successful exit before using the result. On failure age1pq tries to remove it.

By default, decryption to standard output verifies the entire input before
writing any plaintext. It keeps a temporary copy of the ciphertext for a
second pass, so you need free temporary space about the size of the input.
A write error can still interrupt the output.

For a pipeline that can discard partial results, use
`age1pq -d --stream -i key.txt`. It reads standard input in one pass and
writes verified chunks to standard output without a temporary file. You can
also give it a file name. **A later failure can leave the receiver with
incomplete data.** Check age1pq's exit status (in Bash, use
`set -o pipefail`) and discard the result on failure. Do not stream into a
command that makes irreversible changes.

### Keeping files recoverable

Check the recipient's public key before encrypting. For your own backups,
decrypt to a new file and compare it with the original before removing the
original. Keep the secret key safe for as long as you need the encrypted files.
Anyone with the public key can encrypt to it. If you need to verify the
[sender's identity](https://words.filippo.io/age-authentication/), use a
separate signature or an authenticated channel.

Encryption accepts only post-quantum recipients. You can still decrypt older
files with classic `AGE-SECRET-KEY-1…` keys. For long-term storage, follow
[age's migration guidance](https://age-encryption.org/pq-warning) and
re-encrypt those files to a new post-quantum key.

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
encrypt and decrypt files and text. Chrome and Edge can stream the result
directly to a file you choose. Other browsers offer a download.

When you generate another key, the page updates the automatically filled
recipient and keeps recipients you entered yourself. Save the previous
secret key first if you still need it.

Some browsers temporarily store the result in the site's private file
system (OPFS) so you can download it again. This can include decrypted
files. After saving the download, use the page's delete button to remove
the temporary copy. Closing the tab alone may leave it on disk.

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
