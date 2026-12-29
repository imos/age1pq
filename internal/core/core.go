// Package core holds the encryption and decryption logic shared by the
// native CLI and the browser (WebAssembly) build.
//
// All cryptography is delegated to the public API of filippo.io/age. This
// package only parses keys, wires readers and writers together, and handles
// the ASCII armor.
package core

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"filippo.io/age"
	"filippo.io/age/armor"
)

// Key is a freshly generated post-quantum hybrid key pair.
type Key struct {
	Identity  string // AGE-SECRET-KEY-PQ-1...
	Recipient string // age1pq1...
	Created   time.Time
}

// GenerateKey generates a new ML-KEM-768 + X25519 hybrid key pair.
func GenerateKey() (*Key, error) {
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		return nil, err
	}
	return &Key{
		Identity:  id.String(),
		Recipient: id.Recipient().String(),
		Created:   time.Now(),
	}, nil
}

// File returns the key in the same format as age-keygen writes.
func (k *Key) File() string {
	return fmt.Sprintf("# created: %s\n# public key: %s\n%s\n",
		k.Created.Format(time.RFC3339), k.Recipient, k.Identity)
}

// ParseIdentities parses an identity file. Both post-quantum hybrid
// (AGE-SECRET-KEY-PQ-1) and classic X25519 (AGE-SECRET-KEY-1) identities are
// accepted, so that existing files can still be decrypted.
func ParseIdentities(r io.Reader) ([]age.Identity, error) {
	return age.ParseIdentities(r)
}

// ParseRecipients parses recipients, one per line, ignoring empty lines and
// comments. Only post-quantum recipients (age1pq1...) are accepted.
func ParseRecipients(r io.Reader) ([]age.Recipient, error) {
	return age.ParsePostQuantumRecipients(r)
}

// ParseRecipientStrings parses recipients given one by one (e.g. -r flags).
func ParseRecipientStrings(rs []string) ([]age.Recipient, error) {
	var out []age.Recipient
	for _, s := range rs {
		s = strings.TrimSpace(s)
		if strings.ContainsAny(s, "\n#") || s == "" {
			return nil, fmt.Errorf("invalid recipient %q", s)
		}
		r, err := age.ParsePostQuantumRecipients(strings.NewReader(s))
		if err != nil {
			return nil, fmt.Errorf("invalid recipient %q: %v", s, unwrapLine(err))
		}
		out = append(out, r...)
	}
	return out, nil
}

func unwrapLine(err error) error {
	msg := err.Error()
	if rest, ok := strings.CutPrefix(msg, "error at line 1: "); ok {
		return errors.New(rest)
	}
	return err
}

// RecipientsOf returns the recipient strings for the identities in an
// identity file, like age-keygen -y.
func RecipientsOf(r io.Reader) ([]string, error) {
	ids, err := age.ParseIdentities(r)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, id := range ids {
		switch id := id.(type) {
		case *age.HybridIdentity:
			out = append(out, id.Recipient().String())
		case *age.X25519Identity:
			out = append(out, id.Recipient().String())
		default:
			return nil, fmt.Errorf("unsupported identity type %T", id)
		}
	}
	return out, nil
}

// Encrypt encrypts src to recipients and writes the result to dst. If
// armored is true, the output is PEM-like ASCII armor.
func Encrypt(dst io.Writer, src io.Reader, recipients []age.Recipient, armored bool) error {
	if len(recipients) == 0 {
		return errors.New("no recipients specified")
	}
	out := dst
	var a io.WriteCloser
	if armored {
		a = armor.NewWriter(dst)
		out = a
	}
	w, err := age.Encrypt(out, recipients...)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, src); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	if a != nil {
		if err := a.Close(); err != nil {
			return err
		}
	}
	return nil
}

// maxArmorWhitespace is how much leading whitespace is skipped when looking
// for the armor header. It is the same limit as the age CLI uses.
const maxArmorWhitespace = 1024

// looksArmored reports whether start, the beginning of a file, is ASCII
// armored. It uses the same rule as the age CLI, so malformed armor headers
// are reported as header errors, as age does.
func looksArmored(start []byte) bool {
	return bytes.HasPrefix(bytes.TrimSpace(start), []byte(armor.Header))
}

// Decrypt decrypts src with identities and writes the plaintext to dst.
// ASCII armor is detected automatically, like the age CLI does.
//
// Note that, as with any streaming age decryption, a failure in the middle
// of the payload is reported only after the preceding (authenticated) chunks
// have been written to dst. Callers must discard dst when an error is
// returned.
func Decrypt(dst io.Writer, src io.Reader, identities []age.Identity) error {
	if len(identities) == 0 {
		return errors.New("no identities specified")
	}
	br := bufio.NewReaderSize(src, 64*1024)
	var in io.Reader = br
	start, _ := br.Peek(maxArmorWhitespace + len(armor.Header))
	if looksArmored(start) {
		in = armor.NewReader(br)
	}
	r, err := age.Decrypt(in, identities...)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, r)
	return err
}
