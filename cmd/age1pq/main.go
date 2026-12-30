// Command age1pq encrypts and decrypts files with age post-quantum hybrid
// keys (ML-KEM-768 + X25519). The files it writes are regular age files and
// can be read by age v1.4.0+ and rage v0.13.0+, and vice versa.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/debug"
	"strings"

	"filippo.io/age"
	"github.com/imos/age1pq/internal/core"
)

// version is set at release time with -ldflags "-X main.version=...".
var version = ""

const usage = `Usage:
    age1pq [-e] [-a] [-o OUTPUT] (-r RECIPIENT | -R PATH)... [INPUT]
    age1pq -e [-a] [-o OUTPUT] (-r RECIPIENT | -R PATH | -i PATH)... [INPUT]
    age1pq -d [-o OUTPUT] -i PATH... [INPUT]
    age1pq -d --stream -i PATH... [INPUT]
    age1pq keygen [-o OUTPUT]
    age1pq keygen -y [-o OUTPUT] [INPUT]
    age1pq version

Options:
    -e, --encrypt               Encrypt the input. Default unless -i is used.
    -d, --decrypt               Decrypt the input to the output.
        --stream                Decrypt to stdout in one pass. See warning below.
    -o, --output OUTPUT         Write the result to a new file at path OUTPUT.
    -a, --armor                 Encrypt to a PEM encoded format.
    -r, --recipient RECIPIENT   Encrypt to the specified age1pq1... RECIPIENT. Can be repeated.
    -R, --recipients-file PATH  Encrypt to the recipients listed at PATH. Can be repeated.
    -i, --identity PATH         Use the identity file at PATH. Requires -e or -d. Can be repeated.

INPUT defaults to standard input, and OUTPUT defaults to standard output.
"-" means standard input or output. Only one of INPUT, -R or -i may read
standard input, and only once. Existing output files are never overwritten
by -o. On Unix, decrypted files and secret keys are created with mode 0600.
By default, decryption to standard output uses a temporary copy of the
ciphertext to verify the entire input before releasing any plaintext.
With --stream, verified chunks go to stdout without a temporary file.
A later error can leave a partial result. Discard it if age1pq fails.

Only post-quantum hybrid recipients (age1pq1...) are accepted for
encryption. Identity files may contain AGE-SECRET-KEY-PQ-1... keys and, for
decrypting old files, classic AGE-SECRET-KEY-1... keys.

keygen generates a new post-quantum hybrid key pair, in the same format as
age-keygen. The public key is also printed to standard error when the output
is not a terminal. keygen -y converts an identity file to recipients.

age1pq is a thin wrapper around filippo.io/age. See
https://github.com/imos/age1pq for details and licenses.
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "age1pq: error: %v\n", err)
		os.Exit(1)
	}
}

func getVersion() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "(devel)"
}

type options struct {
	encrypt, decrypt, armor, help, yflag, stream bool
	output                                       string
	recipients, recipientFiles, idFiles          []string
	inputs                                       []string
}

func parseArgs(args []string, allowed string) (*options, error) {
	o := &options{}
	needValue := func(i *int, name string) (string, error) {
		if *i+1 >= len(args) {
			return "", fmt.Errorf("flag %s needs a value", name)
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			o.inputs = append(o.inputs, args[i+1:]...)
			break
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			o.inputs = append(o.inputs, a)
			continue
		}
		name, val, hasVal := strings.Cut(a, "=")
		get := func() (string, error) {
			if hasVal {
				return val, nil
			}
			return needValue(&i, name)
		}
		var err error
		var key string
		switch name {
		case "-h", "--help":
			key = "h"
			o.help = true
		case "-e", "--encrypt":
			key = "e"
			o.encrypt = true
		case "-d", "--decrypt":
			key = "d"
			o.decrypt = true
		case "--stream":
			key = "s"
			o.stream = true
		case "-a", "--armor":
			key = "a"
			o.armor = true
		case "-y":
			key = "y"
			o.yflag = true
		case "-o", "--output":
			key = "o"
			o.output, err = get()
		case "-r", "--recipient":
			key = "r"
			var v string
			v, err = get()
			o.recipients = append(o.recipients, v)
		case "-R", "--recipients-file":
			key = "R"
			var v string
			v, err = get()
			o.recipientFiles = append(o.recipientFiles, v)
		case "-i", "--identity":
			key = "i"
			var v string
			v, err = get()
			o.idFiles = append(o.idFiles, v)
		default:
			return nil, fmt.Errorf("unknown flag %s (see age1pq --help)", a)
		}
		if err != nil {
			return nil, err
		}
		if !strings.Contains(allowed, key) {
			return nil, fmt.Errorf("flag %s is not allowed here (see age1pq --help)", name)
		}
		if hasVal && strings.Contains("hedasy", key) {
			return nil, fmt.Errorf("flag %s does not take a value", name)
		}
	}
	if len(o.inputs) > 1 {
		return nil, errors.New("too many INPUT arguments")
	}
	return o, nil
}

func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "keygen":
			return runKeygen(args[1:])
		case "version", "--version":
			fmt.Println(getVersion())
			return nil
		}
	}
	o, err := parseArgs(args, "hedaorRis")
	if err != nil {
		return err
	}
	if o.help || len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return nil
	}
	if o.encrypt && o.decrypt {
		return errors.New("-e/--encrypt can't be used with -d/--decrypt")
	}
	if o.stream && (!o.decrypt || !toStdout(o.output)) {
		return errors.New("--stream requires -d/--decrypt with standard output")
	}
	if len(o.idFiles) > 0 && !o.encrypt && !o.decrypt {
		return errors.New("-i/--identity requires -e/--encrypt or -d/--decrypt")
	}
	stdinUsed := len(o.inputs) == 0 || o.inputs[0] == "-"
	for _, paths := range [][]string{o.recipientFiles, o.idFiles} {
		for _, path := range paths {
			if path == "-" {
				if stdinUsed {
					return errors.New("standard input can't be used more than once (INPUT defaults to standard input)")
				}
				stdinUsed = true
			}
		}
	}
	if o.decrypt {
		return runDecrypt(o)
	}
	return runEncrypt(o)
}

func runEncrypt(o *options) error {
	var recipients []age.Recipient
	rs, err := core.ParseRecipientStrings(o.recipients)
	if err != nil {
		return fmt.Errorf("-r: %w", err)
	}
	recipients = append(recipients, rs...)
	for _, path := range o.recipientFiles {
		f, err := openInput(path)
		if err != nil {
			return err
		}
		rs, err := core.ParseRecipients(f)
		f.Close()
		if err != nil {
			return fmt.Errorf("recipients file %q: %v", path, err)
		}
		recipients = append(recipients, rs...)
	}
	for _, path := range o.idFiles {
		f, err := openInput(path)
		if err != nil {
			return err
		}
		strs, err := core.RecipientsOf(f)
		f.Close()
		if err != nil {
			return fmt.Errorf("identity file %q: %v", path, err)
		}
		rs, err := core.ParseRecipientStrings(strs)
		if err != nil {
			return fmt.Errorf("identity file %q: %v", path, err)
		}
		recipients = append(recipients, rs...)
	}
	if len(recipients) == 0 {
		return errors.New("missing recipients: use -r, -R, or -e -i (see age1pq --help)")
	}
	in, err := openInputArg(o.inputs)
	if err != nil {
		return err
	}
	defer in.Close()
	if toStdout(o.output) && !o.armor && isTerminal(os.Stdout) {
		return errors.New("refusing to write binary output to a terminal: use -a or -o")
	}
	return withOutput(o.output, 0o666, func(w io.Writer) error {
		return core.Encrypt(w, in, recipients, o.armor)
	})
}

func runDecrypt(o *options) error {
	if len(o.recipients) > 0 || len(o.recipientFiles) > 0 {
		return errors.New("-r/-R can't be used with -d/--decrypt")
	}
	if o.armor {
		return errors.New("-a/--armor can't be used with -d/--decrypt; armor is detected automatically")
	}
	if len(o.idFiles) == 0 {
		return errors.New("missing identity: use -i (see age1pq --help)")
	}
	var ids []age.Identity
	for _, path := range o.idFiles {
		f, err := openInput(path)
		if err != nil {
			return err
		}
		is, err := core.ParseIdentities(f)
		f.Close()
		if err != nil {
			return fmt.Errorf("identity file %q: %v", path, err)
		}
		ids = append(ids, is...)
	}
	in, err := openInputArg(o.inputs)
	if err != nil {
		return err
	}
	defer in.Close()
	return withOutput(o.output, 0o600, func(w io.Writer) error {
		if toStdout(o.output) && !o.stream {
			return verifyThenDecrypt(w, in, ids)
		}
		return core.Decrypt(w, in, ids)
	})
}

// A pipe can't take back plaintext if a later chunk fails verification.
// Keep only ciphertext on disk, even for non-seekable or changing inputs.
// Tee during verification so a wrong key still fails at the header.
func verifyThenDecrypt(dst io.Writer, src io.Reader, ids []age.Identity) (err error) {
	tmp, err := os.CreateTemp("", "age1pq-*")
	if err != nil {
		return fmt.Errorf("failed to create temporary file for ciphertext: %w", err)
	}
	if runtime.GOOS == "windows" {
		// Windows doesn't allow removing the file until it's closed.
		defer func() { err = errors.Join(err, tmp.Close(), os.Remove(tmp.Name())) }()
	} else {
		// Unlink now so even an interrupted pipeline leaves no file behind.
		if err := os.Remove(tmp.Name()); err != nil {
			return errors.Join(err, tmp.Close())
		}
		defer func() { err = errors.Join(err, tmp.Close()) }()
	}
	if err := core.Decrypt(io.Discard, io.TeeReader(src, tmp), ids); err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return core.Decrypt(dst, tmp, ids)
}

func runKeygen(args []string) error {
	o, err := parseArgs(args, "hoy")
	if err != nil {
		return err
	}
	if o.help {
		fmt.Fprint(os.Stderr, usage)
		return nil
	}
	if o.yflag {
		in, err := openInputArg(o.inputs)
		if err != nil {
			return err
		}
		defer in.Close()
		rs, err := core.RecipientsOf(in)
		if err != nil {
			return err
		}
		return withOutput(o.output, 0o666, func(w io.Writer) error {
			_, err := io.WriteString(w, strings.Join(rs, "\n")+"\n")
			return err
		})
	}
	if len(o.inputs) > 0 {
		return errors.New("keygen does not take an INPUT argument without -y")
	}
	k, err := core.GenerateKey()
	if err != nil {
		return err
	}
	if err := withOutput(o.output, 0o600, func(w io.Writer) error {
		_, err := io.WriteString(w, k.File())
		return err
	}); err != nil {
		return err
	}
	if !toStdout(o.output) || !isTerminal(os.Stdout) {
		fmt.Fprintf(os.Stderr, "Public key: %s\n", k.Recipient)
	}
	return nil
}

func openInput(path string) (io.ReadCloser, error) {
	if path == "-" {
		return io.NopCloser(os.Stdin), nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open %q: %v", path, err)
	}
	return f, nil
}

func openInputArg(inputs []string) (io.ReadCloser, error) {
	if len(inputs) == 0 {
		return io.NopCloser(os.Stdin), nil
	}
	return openInput(inputs[0])
}

func toStdout(path string) bool {
	return path == "" || path == "-"
}

// withOutput writes to a new file or standard output. Only the file we
// created may be removed if writing, flushing or closing it fails.
func withOutput(path string, perm os.FileMode, f func(io.Writer) error) error {
	file := os.Stdout
	var err error
	if !toStdout(path) {
		file, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if err != nil {
			return fmt.Errorf("failed to create output file: %w", err)
		}
	}
	bw := bufio.NewWriterSize(file, 1<<20)
	err = f(bw)
	if err == nil {
		err = bw.Flush()
	}
	if file == os.Stdout {
		return err
	}
	created, statErr := file.Stat()
	if err = errors.Join(err, file.Close()); err == nil {
		return nil
	}
	if statErr != nil {
		return errors.Join(err, statErr)
	}
	current, statErr := os.Lstat(path)
	if statErr != nil {
		return errors.Join(err, statErr)
	}
	if !os.SameFile(created, current) {
		return errors.Join(err, fmt.Errorf("refusing to remove replaced output file %q", path))
	}
	return errors.Join(err, os.Remove(path))
}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}
