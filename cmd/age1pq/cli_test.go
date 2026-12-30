package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// buildCLI builds the age1pq binary into a temporary directory.
func buildCLI(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("cannot run subprocesses")
	}
	bin := filepath.Join(t.TempDir(), "age1pq")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build failed: %v\n%s", err, out)
	}
	return bin
}

func runOK(t *testing.T, stdin []byte, name string, args ...string) []byte {
	t.Helper()
	out, err := tryRun(stdin, name, args...)
	if err != nil {
		t.Fatalf("%s %s: %v", filepath.Base(name), strings.Join(args, " "), err)
	}
	return out
}

func tryRun(stdin []byte, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.Bytes(), fmt.Errorf("%v: %s", err, stderr.String())
	}
	return stdout.Bytes(), nil
}

func writeFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestCLI(t *testing.T) {
	bin := buildCLI(t)
	dir := t.TempDir()
	key := filepath.Join(dir, "key.txt")
	runOK(t, nil, bin, "keygen", "-o", key)
	if _, err := tryRun(nil, bin, "keygen", "-o", key); err == nil {
		t.Error("keygen overwrote an existing file")
	}
	recipient := strings.TrimSpace(string(runOK(t, nil, bin, "keygen", "-y", key)))
	if !strings.HasPrefix(recipient, "age1pq1") {
		t.Fatalf("unexpected recipient %q", recipient)
	}
	rfile := writeFile(t, dir, "recipients.txt", []byte("# comment\n"+recipient+"\n"))
	plain := make([]byte, 200<<10)
	rand.Read(plain)
	in := writeFile(t, dir, "plain", plain)

	cases := [][]string{
		{"-r", recipient},
		{"-R", rfile},
		{"-e", "-i", key},
		{"-a", "-r", recipient},
		{"--armor", "--recipient=" + recipient},
	}
	for i, args := range cases {
		enc := filepath.Join(dir, fmt.Sprintf("enc%d", i))
		runOK(t, nil, bin, append(append([]string{}, args...), "-o", enc, in)...)
		dec := runOK(t, nil, bin, "-d", "-i", key, enc)
		if !bytes.Equal(dec, plain) {
			t.Errorf("%v: plaintext mismatch", args)
		}
		// Standard input and output.
		encStdin := runOK(t, plain, bin, args...)
		dec = runOK(t, encStdin, bin, "--decrypt", "--identity", key, "-")
		if !bytes.Equal(dec, plain) {
			t.Errorf("%v (stdin): plaintext mismatch", args)
		}
	}

	other := filepath.Join(dir, "other.txt")
	runOK(t, nil, bin, "keygen", "-o", other)
	enc := runOK(t, plain, bin, "-r", recipient)
	ciphertext := writeFile(t, dir, "ciphertext", enc)
	t.Run("existing files", func(t *testing.T) {
		check := func(path string, args ...string) {
			t.Helper()
			before := readFile(t, path)
			_, err := tryRun(nil, bin, append(args, "-o", path)...)
			if err == nil || !strings.Contains(err.Error(), "failed to create output file") {
				t.Errorf("expected refusal to overwrite %s, got %v", path, err)
			}
			if !bytes.Equal(readFile(t, path), before) {
				t.Fatalf("changed %s", path)
			}
		}
		check(in, "-r", recipient, in)
		check(ciphertext, "-d", "-i", key, ciphertext)
		check(in, "-d", "-i", other, ciphertext)
		check(key, "keygen", "-y", key)
		check(key, "-e", "-i", key, in)
		check(rfile, "-R", rfile, in)
		link := filepath.Join(dir, "hardlink")
		if err := os.Link(in, link); err != nil {
			t.Fatal(err)
		}
		check(link, "-r", recipient, in)
		if runtime.GOOS != "windows" {
			link := filepath.Join(dir, "symlink")
			if err := os.Symlink(in, link); err != nil {
				t.Fatal(err)
			}
			check(link, "-r", recipient, in)
		}
	})
	t.Run("private files", func(t *testing.T) {
		restored := filepath.Join(dir, "restored")
		runOK(t, nil, bin, "-d", "-i", key, "-o", restored, ciphertext)
		if !bytes.Equal(readFile(t, restored), plain) {
			t.Fatal("plaintext mismatch")
		}
		if runtime.GOOS != "windows" {
			for _, path := range []string{key, restored} {
				fi, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				if got := fi.Mode().Perm(); got != 0o600 {
					t.Errorf("%s: mode %o, want 600", path, got)
				}
			}
		}
	})
	t.Run("input selection", func(t *testing.T) {
		for _, args := range [][]string{
			{"-R", "-"}, {"-R", "-", "-"}, {"-e", "-i", "-"}, {"-d", "-i", "-", "-"},
			{"-R", "-", "-R", "-", in}, {"-e", "-R", "-", "-i", "-", in},
			{"-d", "--identity=-", "-i", "-", ciphertext},
		} {
			if _, err := tryRun(nil, bin, args...); err == nil || !strings.Contains(err.Error(), "standard input") {
				t.Errorf("%v: expected duplicate standard input error, got %v", args, err)
			}
		}
		if _, err := tryRun(plain, bin, "-i", key); err == nil || !strings.Contains(err.Error(), "requires -e") {
			t.Errorf("expected missing mode error, got %v", err)
		}
		fromStdin := runOK(t, readFile(t, rfile), bin, "-R", "-", in)
		got := runOK(t, readFile(t, key), bin, "-d", "-i", "-", writeFile(t, dir, "fromStdin", fromStdin))
		if !bytes.Equal(got, plain) {
			t.Fatal("plaintext mismatch using keys on standard input")
		}
	})
	t.Run("recipient errors", func(t *testing.T) {
		for _, value := range []string{"AGE-SECRET-KEY-PQ-1SENTINEL", "age1pq1SENTINEL", "#SENTINEL", recipient + "\n#SENTINEL"} {
			_, err := tryRun(nil, bin, "-r", recipient, "--recipient="+value)
			if err == nil || !strings.Contains(err.Error(), "-r: invalid recipient #2") || strings.Contains(err.Error(), "SENTINEL") {
				t.Errorf("expected a redacted error for the second recipient, got %v", err)
			}
		}
	})
	t.Run("temporary file unavailable", func(t *testing.T) {
		// Point the temporary directory at a regular file.
		for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
			t.Setenv(name, in)
		}
		got, err := tryRun(enc, bin, "-d", "-i", key)
		if err == nil || !strings.Contains(err.Error(), "temporary file") || len(got) != 0 {
			t.Errorf("expected a temporary file error without plaintext, got %d bytes and %v", len(got), err)
		}
		if got := runOK(t, enc, bin, "-d", "--stream", "-i", key); !bytes.Equal(got, plain) {
			t.Error("streaming without temporary storage: plaintext mismatch")
		}
		dst := filepath.Join(dir, "direct")
		runOK(t, enc, bin, "-d", "-i", key, "-o", dst)
		if !bytes.Equal(readFile(t, dst), plain) {
			t.Error("file output without temporary storage: plaintext mismatch")
		}
	})
	t.Run("stream requires decryption to stdout", func(t *testing.T) {
		for _, args := range [][]string{
			{"-e", "--stream", "-i", key},
			{"-d", "--stream", "-i", key, "-o", filepath.Join(dir, "unused")},
			{"-d", "--stream=false", "-i", key},
			{"keygen", "--stream"},
		} {
			if _, err := tryRun(enc, bin, args...); err == nil || !strings.Contains(err.Error(), "--stream") {
				t.Errorf("%v: expected a --stream usage error, got %v", args, err)
			}
		}
		if got, err := tryRun(enc, bin, "-d", "--stream", "-i", other); err == nil || len(got) != 0 {
			t.Errorf("wrong identity in streaming mode: got %d bytes and error %v", len(got), err)
		}
	})

	// Failures must not leave a partial output file behind.
	out := filepath.Join(dir, "should-not-exist")
	if _, err := tryRun(enc, bin, "-d", "-i", other, "-o", out); err == nil {
		t.Error("decrypted with the wrong key")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Error("output file left behind after a failure")
	}
	enc[len(enc)-1] ^= 1
	if got, err := tryRun(enc, bin, "-d", "-i", key); err == nil || len(got) != 0 {
		t.Errorf("corrupt input: got %d bytes on stdout and error %v", len(got), err)
	}
	if _, err := tryRun(enc, bin, "-d", "-i", key, "-o", out); err == nil {
		t.Error("decrypted a corrupted file")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Error("output file left behind after a failure")
	}

	// Classic X25519 recipients are refused.
	if _, err := tryRun(plain, bin, "-r", "age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p"); err == nil {
		t.Error("encrypted to a classic recipient")
	}
	for _, args := range [][]string{{"-d", "-r", recipient}, {"-d", "-a", "-i", key}, {"-e", "-d"}, {"--bogus"}, {"-r"}} {
		if _, err := tryRun(plain, bin, args...); err == nil {
			t.Errorf("%v: expected an error", args)
		}
	}
}

func TestTruncatedInput(t *testing.T) {
	bin := buildCLI(t)
	dir := t.TempDir()
	key := filepath.Join(dir, "key")
	runOK(t, nil, bin, "keygen", "-o", key)
	// Exceed the output buffer so dropping only its unflushed tail can't pass.
	plain := make([]byte, 2<<20)
	rand.Read(plain)
	spool := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, spool)
	}
	for _, args := range [][]string{{"-e", "-i", key}, {"-e", "-a", "-i", key}} {
		enc := runOK(t, plain, bin, args...)
		if got := runOK(t, enc, bin, "-d", "-i", key); !bytes.Equal(got, plain) {
			t.Fatal("plaintext mismatch")
		}
		truncated := enc[:len(enc)-8]
		if got := runOK(t, enc, bin, "-d", "--stream", "-i", key, "-o", "-"); !bytes.Equal(got, plain) {
			t.Fatal("streamed plaintext mismatch")
		}
		// Only an explicit --stream may send a prefix on incomplete input.
		got, err := tryRun(truncated, bin, "-d", "--stream", "-i", key)
		if err == nil || len(got) == 0 || len(got) >= len(plain) || !bytes.HasPrefix(plain, got) {
			t.Errorf("truncated stream: got %d bytes and error %v", len(got), err)
		}
		path := writeFile(t, dir, "truncated", truncated)
		out := filepath.Join(dir, "partial")
		for _, args := range [][]string{{}, {"-o", "-", path}, {"-o", out, path}} {
			got, err := tryRun(truncated, bin, append([]string{"-d", "-i", key}, args...)...)
			if err == nil || len(got) != 0 {
				t.Errorf("truncated input: got %d bytes on stdout and error %v", len(got), err)
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Fatalf("partial file left behind: %v", err)
			}
		}
		if files, err := os.ReadDir(spool); err != nil || len(files) != 0 {
			t.Fatalf("temporary directory: %v, %v", files, err)
		}
	}
}

func TestOutputReplacedOnFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cannot rename an open file on Windows")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "result")
	failure := errors.New("write failed")
	err := withOutput(path, 0o600, func(io.Writer) error {
		if err := os.Rename(path, path+".old"); err != nil {
			t.Fatal(err)
		}
		writeFile(t, dir, "result", []byte("replacement"))
		return failure
	})
	if !errors.Is(err, failure) || !strings.Contains(err.Error(), path) {
		t.Errorf("expected both the write error and the cleanup path, got %v", err)
	}
	if string(readFile(t, path)) != "replacement" {
		t.Error("replacement file changed")
	}
}
