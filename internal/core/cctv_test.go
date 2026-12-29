package core

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"strings"
	"testing"

	agetest "c2sp.org/CCTV/age"
	"filippo.io/age"
	"filippo.io/age/armor"
)

// TestCCTV runs every age test vector from C2SP/CCTV through Decrypt, which
// is what both the CLI and the browser build use. Armor is detected by
// Decrypt itself, so the test also checks that the detection agrees with the
// "armored" flag of each vector.
func TestCCTV(t *testing.T) {
	entries, err := fs.ReadDir(agetest.Vectors, ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 147 {
		t.Errorf("expected 147 vectors, found %d", len(entries))
	}
	counts := map[string]int{}
	for _, e := range entries {
		name := e.Name()
		data, err := fs.ReadFile(agetest.Vectors, name)
		if err != nil {
			t.Fatal(err)
		}
		v := parseVector(t, name, data)
		counts[v.expect]++
		t.Run(name, func(t *testing.T) { checkVector(t, v) })
	}
	t.Logf("vectors by expectation: %v", counts)
}

type vector struct {
	expect      string
	payloadHash []byte
	identities  []age.Identity
	armored     bool
	file        []byte
}

func parseVector(t *testing.T, name string, data []byte) *vector {
	v := &vector{}
	compressed := false
	rest := data
	for {
		line, r, ok := bytes.Cut(rest, []byte("\n"))
		if !ok {
			t.Fatalf("%s: no payload", name)
		}
		rest = r
		if len(line) == 0 {
			break
		}
		key, value, _ := strings.Cut(string(line), ": ")
		switch key {
		case "expect":
			v.expect = value
		case "payload":
			h, err := hex.DecodeString(value)
			if err != nil {
				t.Fatal(err)
			}
			v.payloadHash = h
		case "identity":
			ids, err := ParseIdentities(strings.NewReader(value))
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			v.identities = append(v.identities, ids...)
		case "passphrase":
			// The CLI does not offer passphrases, but Decrypt accepts any
			// age.Identity, so these vectors are checked too.
			id, err := age.NewScryptIdentity(value)
			if err != nil {
				t.Fatal(err)
			}
			v.identities = append(v.identities, id)
		case "armored":
			v.armored = true
		case "compressed":
			if value != "zlib" {
				t.Fatalf("%s: unknown compression %q", name, value)
			}
			compressed = true
		case "file key", "comment":
		default:
			t.Fatalf("%s: unknown header key %q", name, key)
		}
	}
	if compressed {
		zr, err := zlib.NewReader(bytes.NewReader(rest))
		if err != nil {
			t.Fatal(err)
		}
		if rest, err = io.ReadAll(zr); err != nil {
			t.Fatal(err)
		}
	}
	v.file = rest
	return v
}

func checkVector(t *testing.T, v *vector) {
	if v.armored && v.expect == "success" && !looksArmored(v.file) {
		t.Error("armored vector not detected as armored")
	}
	var out bytes.Buffer
	err := Decrypt(&out, bytes.NewReader(v.file), v.identities)
	sum := sha256.Sum256(out.Bytes())
	switch v.expect {
	case "success":
		if err != nil {
			t.Fatalf("expected success, got: %v", err)
		}
		if !bytes.Equal(sum[:], v.payloadHash) {
			t.Fatal("payload hash mismatch")
		}
	case "payload failure":
		if err == nil {
			t.Fatal("expected payload failure, got success")
		}
		if v.payloadHash != nil && !bytes.Equal(sum[:], v.payloadHash) {
			t.Errorf("partial payload hash mismatch (read %d bytes)", out.Len())
		}
	case "armor failure":
		if err == nil {
			t.Fatal("expected armor failure, got success")
		}
		// A file whose armor header is itself malformed is not detected as
		// armored (same as the age CLI) and fails as a binary header.
		if e := new(armor.Error); looksArmored(v.file) && !errors.As(err, &e) {
			t.Fatalf("expected an armor error, got: %v", err)
		}
	case "no match":
		if e := new(age.NoIdentityMatchError); !errors.As(err, &e) {
			t.Fatalf("expected no match, got: %v", err)
		}
	case "HMAC failure":
		if err == nil || !strings.HasSuffix(err.Error(), "bad header MAC") {
			t.Fatalf("expected HMAC failure, got: %v", err)
		}
	case "header failure":
		if err == nil {
			t.Fatal("expected header failure, got success")
		}
		if e := new(age.NoIdentityMatchError); errors.As(err, &e) {
			t.Fatalf("expected header failure, got no match: %v", err)
		}
		if e := new(armor.Error); errors.As(err, &e) {
			t.Fatalf("expected header failure, got armor error: %v", err)
		}
	default:
		t.Fatalf("unknown expectation %q", v.expect)
	}
	if err != nil {
		t.Log(err)
	}
}
