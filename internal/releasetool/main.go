// Command releasetool builds release assets that need more than "go build":
//
//	releasetool licenses -o THIRD_PARTY_LICENSES BINARY...
//	releasetool web -wasm age1pq.wasm -wasm-exec wasm_exec.js -licenses THIRD_PARTY_LICENSES \
//		[-extra-licenses FILE,...] -build LABEL -version V -o age1pq.html
//
// It must be run from the repository root (it reads web/ and vendor/).
package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/base64"
	"flag"
	"fmt"
	"html"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

func main() {
	log.SetFlags(0)
	log.SetPrefix("releasetool: ")
	if len(os.Args) < 2 {
		log.Fatal("usage: releasetool (licenses|web) ...")
	}
	switch os.Args[1] {
	case "licenses":
		licenses(os.Args[2:])
	case "web":
		web(os.Args[2:])
	default:
		log.Fatalf("unknown command %q", os.Args[1])
	}
}

func goroot() string {
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		log.Fatalf("go env GOROOT: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// licenses writes the license texts of the Go toolchain and of every module
// linked into the given binaries, taken from vendor/.
func licenses(args []string) {
	fs := flag.NewFlagSet("licenses", flag.ExitOnError)
	out := fs.String("o", "", "output file")
	fs.Parse(args)
	if *out == "" || fs.NArg() == 0 {
		log.Fatal("usage: releasetool licenses -o OUT BINARY...")
	}
	mods := map[string]string{}
	var goVersion string
	for _, bin := range fs.Args() {
		bi, err := buildinfo.ReadFile(bin)
		if err != nil {
			log.Fatalf("%s: %v", bin, err)
		}
		goVersion = bi.GoVersion
		for _, d := range bi.Deps {
			if d.Replace != nil {
				log.Fatalf("%s: replaced module %s is not supported", bin, d.Path)
			}
			mods[d.Path] = d.Version
		}
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "age1pq is released under the BSD Zero Clause License (see LICENSE).\n")
	fmt.Fprintf(&b, "Its binaries and its web page also contain the following software.\n\n")
	section := func(title, file string) {
		text, err := os.ReadFile(file)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Fprintf(&b, "================================================================\n%s\n================================================================\n\n%s\n", title, bytes.TrimSpace(text))
		b.WriteString("\n")
	}
	section("The Go programming language "+goVersion+" (standard library, runtime and wasm_exec.js)\nhttps://go.dev/", goLicense())
	paths := make([]string, 0, len(mods))
	for p := range mods {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		section(p+" "+mods[p], filepath.Join("vendor", p, "LICENSE"))
	}
	if err := os.WriteFile(*out, b.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
}

// goLicense finds the LICENSE file of the Go toolchain. Homebrew moves it
// one directory up from GOROOT.
func goLicense() string {
	root := goroot()
	for _, p := range []string{filepath.Join(root, "LICENSE"), filepath.Join(root, "..", "LICENSE")} {
		if b, err := os.ReadFile(p); err == nil && bytes.Contains(b, []byte("The Go Authors")) {
			return p
		}
	}
	log.Fatalf("LICENSE of the Go toolchain not found near %s", root)
	return ""
}

func cspHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(h[:]) + "'"
}

// web builds the single-file web page: the WebAssembly module is gzipped
// and embedded as base64, and the scripts and style are inlined and allowed
// by hash in the Content-Security-Policy, which forbids network access.
func web(args []string) {
	fs := flag.NewFlagSet("web", flag.ExitOnError)
	wasmPath := fs.String("wasm", "", "GOOS=js WebAssembly module")
	licPath := fs.String("licenses", "", "THIRD_PARTY_LICENSES file")
	version := fs.String("version", "(devel)", "version string")
	wasmExecPath := fs.String("wasm-exec", "", "wasm_exec.js matching the compiler (default: the one of the Go toolchain)")
	extra := fs.String("extra-licenses", "", "comma-separated license files appended to -licenses")
	build := fs.String("build", "Go", "compiler label shown in the page")
	out := fs.String("o", "", "output file")
	fs.Parse(args)
	if *wasmPath == "" || *licPath == "" || *out == "" {
		log.Fatal("usage: releasetool web -wasm FILE -licenses FILE [-version V] -o OUT")
	}
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			log.Fatal(err)
		}
		return string(b)
	}
	tmpl := read("web/index.html")
	style := read("web/style.css")
	script := read("web/app.js")
	if *wasmExecPath == "" {
		*wasmExecPath = filepath.Join(goroot(), "lib", "wasm", "wasm_exec.js")
	}
	wasmExec := read(*wasmExecPath)
	licenses := read(*licPath)
	for _, f := range strings.Split(*extra, ",") {
		if f == "" {
			continue
		}
		licenses += "\n================================================================\n" + filepath.Base(f) +
			"\n================================================================\n\n" + strings.TrimSpace(read(f)) + "\n"
	}
	for name, s := range map[string]string{"app.js": script, "wasm_exec.js": wasmExec, "style.css": style} {
		if strings.Contains(strings.ToLower(s), "</script") || strings.Contains(strings.ToLower(s), "</style") {
			log.Fatalf("%s contains a closing tag", name)
		}
	}
	var gz bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	zw.Write([]byte(read(*wasmPath)))
	zw.Close()
	csp := strings.Join([]string{
		"default-src 'none'",
		"script-src " + cspHash(wasmExec) + " " + cspHash(script) + " 'wasm-unsafe-eval'",
		"style-src " + cspHash(style),
		"connect-src 'none'",
		"img-src 'none'",
		"form-action 'none'",
		"base-uri 'none'",
	}, "; ")
	page := strings.NewReplacer(
		"{{CSP}}", csp,
		"{{STYLE}}", style,
		"{{VERSION}}", html.EscapeString(*version),
		"{{BUILD}}", html.EscapeString(*build),
		"{{LICENSES}}", html.EscapeString(licenses),
		"{{WASM}}", base64.StdEncoding.EncodeToString(gz.Bytes()),
		"{{WASM_EXEC}}", wasmExec,
		"{{SCRIPT}}", script,
	).Replace(tmpl)
	if strings.Contains(page, "{{") && strings.Count(page, "{{") != strings.Count(wasmExec+script, "{{") {
		log.Fatal("unreplaced placeholder in web/index.html")
	}
	if err := os.WriteFile(*out, []byte(page), 0o644); err != nil {
		log.Fatal(err)
	}
}
