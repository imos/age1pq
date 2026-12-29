package core

import (
	"bytes"
	"crypto/rand"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	k1, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	k2, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(k1.Recipient, "age1pq1") || !strings.HasPrefix(k1.Identity, "AGE-SECRET-KEY-PQ-1") {
		t.Fatalf("unexpected key format: %s", k1.Recipient)
	}
	rs, err := ParseRecipientStrings([]string{k1.Recipient, k2.Recipient})
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{0, 1, 64 << 10, 64<<10 + 1, 300 << 10} {
		for _, armored := range []bool{false, true} {
			plain := randomBytes(size)
			var enc bytes.Buffer
			if err := Encrypt(&enc, bytes.NewReader(plain), rs, armored); err != nil {
				t.Fatal(err)
			}
			if got := looksArmored(enc.Bytes()); got != armored {
				t.Fatalf("armored=%v but looksArmored=%v", armored, got)
			}
			for _, k := range []*Key{k1, k2} {
				ids, err := ParseIdentities(strings.NewReader(k.File()))
				if err != nil {
					t.Fatal(err)
				}
				var dec bytes.Buffer
				if err := Decrypt(&dec, bytes.NewReader(enc.Bytes()), ids); err != nil {
					t.Fatalf("size %d armored %v: %v", size, armored, err)
				}
				if !bytes.Equal(dec.Bytes(), plain) {
					t.Fatalf("size %d armored %v: plaintext mismatch", size, armored)
				}
			}
			k3, _ := GenerateKey()
			ids, _ := ParseIdentities(strings.NewReader(k3.Identity))
			if err := Decrypt(new(bytes.Buffer), bytes.NewReader(enc.Bytes()), ids); err == nil {
				t.Fatal("decrypted with the wrong key")
			}
		}
	}
}

func TestRecipientsOf(t *testing.T) {
	k, _ := GenerateKey()
	rs, err := RecipientsOf(strings.NewReader(k.File()))
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 || rs[0] != k.Recipient {
		t.Fatalf("got %v, want %s", rs, k.Recipient)
	}
}

func TestRejectsClassicRecipients(t *testing.T) {
	// An X25519 recipient (from the age README).
	const classic = "age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p"
	if _, err := ParseRecipientStrings([]string{classic}); err == nil {
		t.Error("accepted a classic X25519 recipient")
	}
	if _, err := ParseRecipients(strings.NewReader(classic + "\n")); err == nil {
		t.Error("accepted a classic X25519 recipient in a file")
	}
	if _, err := ParseRecipientStrings([]string{"AGE-SECRET-KEY-PQ-1XXXX"}); err == nil {
		t.Error("accepted an identity as a recipient")
	}
}

func TestNoRecipients(t *testing.T) {
	if err := Encrypt(new(bytes.Buffer), strings.NewReader("x"), nil, false); err == nil {
		t.Error("encrypted to no recipients")
	}
}

// randomBytes reads in small pieces: under TinyGo's WebAssembly runtime, a
// single crypto/rand read is passed to crypto.getRandomValues as is, which
// refuses more than 65536 bytes.
func randomBytes(n int) []byte {
	b := make([]byte, n)
	for i := 0; i < n; i += 32 << 10 {
		rand.Read(b[i:min(n, i+32<<10)])
	}
	return b
}
