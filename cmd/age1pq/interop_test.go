package main

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestInterop checks that age1pq, age (v1.4.0+) and rage (v0.13.0+) can
// read each other's files and keys. It runs only when AGE1PQ_INTEROP=1, and
// then requires age, age-keygen, rage and rage-keygen in PATH.
func TestInterop(t *testing.T) {
	if os.Getenv("AGE1PQ_INTEROP") != "1" {
		t.Skip("set AGE1PQ_INTEROP=1 to run (needs age and rage in PATH)")
	}
	tool := func(name string) string {
		p, err := exec.LookPath(name)
		if err != nil {
			t.Fatalf("%s not found in PATH", name)
		}
		return p
	}
	self := buildCLI(t)
	age, ageKeygen := tool("age"), tool("age-keygen")
	rage, rageKeygen := tool("rage"), tool("rage-keygen")
	t.Logf("age %s", strings.TrimSpace(string(runOK(t, nil, age, "--version"))))
	t.Logf("rage %s", strings.TrimSpace(string(runOK(t, nil, rage, "--version"))))

	dir := t.TempDir()
	type key struct{ name, file, recipient string }
	var keys []key
	for _, g := range []struct {
		name, bin string
		args      []string
	}{
		{"age1pq", self, []string{"keygen", "-o"}},
		{"age", ageKeygen, []string{"-o"}},
		{"rage", rageKeygen, []string{"-o"}},
	} {
		file := filepath.Join(dir, g.name+"-key.txt")
		runOK(t, nil, g.bin, append(g.args, file)...)
		r := strings.TrimSpace(string(runOK(t, nil, self, "keygen", "-y", file)))
		if !strings.HasPrefix(r, "age1pq1") {
			t.Fatalf("%s generated a non post-quantum key: %s", g.name, r)
		}
		// All three tools must agree on the public key.
		if a := strings.TrimSpace(string(runOK(t, nil, ageKeygen, "-y", file))); a != r {
			t.Errorf("age-keygen -y disagrees for %s key", g.name)
		}
		if a := strings.TrimSpace(string(runOK(t, nil, rageKeygen, "-y", file))); a != r {
			t.Errorf("rage-keygen -y disagrees for %s key", g.name)
		}
		keys = append(keys, key{g.name, file, r})
	}

	tools := map[string]string{"age1pq": self, "age": age, "rage": rage}
	order := []string{"age1pq", "age", "rage"}
	sizes := []int{0, 1000, 300<<10 + 7}
	for _, size := range sizes {
		plain := make([]byte, size)
		rand.Read(plain)
		in := writeFile(t, dir, fmt.Sprintf("plain-%d", size), plain)
		for _, enc := range order {
			for _, armored := range []bool{false, true} {
				for i, k := range keys {
					// Encrypt to this key and to a second recipient, so that
					// multi-recipient headers are covered too.
					other := keys[(i+1)%len(keys)]
					name := fmt.Sprintf("%d-%s-armor%v-%s.age", size, enc, armored, k.name)
					out := filepath.Join(dir, name)
					args := []string{"-r", k.recipient, "-r", other.recipient, "-o", out}
					if armored {
						args = append(args, "-a")
					}
					runOK(t, nil, tools[enc], append(args, in)...)
					for _, dec := range order {
						got := runOK(t, nil, tools[dec], "-d", "-i", k.file, out)
						if !bytes.Equal(got, plain) {
							t.Errorf("%s -> %s (size %d, armor %v, %s key): plaintext mismatch", enc, dec, size, armored, k.name)
						}
					}
				}
			}
		}
	}
}
