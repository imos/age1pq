package main

import (
	"bytes"
	"crypto/rand"
	"fmt"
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
		return nil, fmt.Errorf("%v: %s", err, stderr.String())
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

	// Failures must not leave a partial output file behind.
	other := filepath.Join(dir, "other.txt")
	runOK(t, nil, bin, "keygen", "-o", other)
	enc := runOK(t, plain, bin, "-r", recipient)
	out := filepath.Join(dir, "should-not-exist")
	if _, err := tryRun(enc, bin, "-d", "-i", other, "-o", out); err == nil {
		t.Error("decrypted with the wrong key")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Error("output file left behind after a failure")
	}
	enc[len(enc)-1] ^= 1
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
