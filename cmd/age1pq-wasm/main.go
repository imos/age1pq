//go:build js && wasm

// Command age1pq-wasm is the browser build of age1pq. It registers a global
// JavaScript object, age1pq, whose methods call the same internal/core
// package as the CLI.
//
// Streaming: encrypt and decrypt pull input through a read() callback that
// returns a Promise of {done, value: Uint8Array} (the shape of
// ReadableStreamDefaultReader.read) and push output through a write(chunk)
// callback that may return a Promise for backpressure. Neither the input
// nor the output has to fit in memory on the Go side.
package main

import (
	"bufio"
	"errors"
	"io"
	"runtime/debug"
	"strings"
	"syscall/js"

	"github.com/imos/age1pq/internal/core"
)

var version = ""

func getVersion() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "(devel)"
}

func main() {
	api := js.Global().Get("Object").New()
	api.Set("version", getVersion())
	api.Set("generateKey", js.FuncOf(generateKey))
	api.Set("recipientsOf", js.FuncOf(recipientsOf))
	api.Set("encrypt", js.FuncOf(encrypt))
	api.Set("decrypt", js.FuncOf(decrypt))
	js.Global().Set("age1pq", api)
	if cb := js.Global().Get("age1pqReady"); cb.Type() == js.TypeFunction {
		cb.Invoke()
	}
	select {}
}

func jsError(err error) js.Value {
	return js.Global().Get("Error").New(err.Error())
}

// generateKey() => Promise<{identity, recipient, file}>
func generateKey(this js.Value, args []js.Value) any {
	return promiseValue(func() (js.Value, error) {
		k, err := core.GenerateKey()
		if err != nil {
			return js.Undefined(), err
		}
		o := js.Global().Get("Object").New()
		o.Set("identity", k.Identity)
		o.Set("recipient", k.Recipient)
		o.Set("file", k.File())
		return o, nil
	})
}

// recipientsOf(identityText) => Promise<string[]>
func recipientsOf(this js.Value, args []js.Value) any {
	var text string
	if len(args) == 1 && args[0].Type() == js.TypeString {
		text = args[0].String()
	}
	return promiseValue(func() (js.Value, error) {
		rs, err := core.RecipientsOf(strings.NewReader(text))
		if err != nil {
			return js.Undefined(), err
		}
		out := js.Global().Get("Array").New()
		for _, r := range rs {
			out.Call("push", r)
		}
		return out, nil
	})
}

func promise(f func() error) js.Value {
	return promiseValue(func() (js.Value, error) { return js.Undefined(), f() })
}

// promiseValue runs f in a new goroutine and returns a JavaScript Promise that
// settles with its result. Running f outside the callback lets it wait on
// other Promises without blocking the event loop.
func promiseValue(f func() (js.Value, error)) js.Value {
	var handler js.Func
	handler = js.FuncOf(func(this js.Value, args []js.Value) any {
		resolve, reject := args[0], args[1]
		go func() {
			defer handler.Release()
			defer func() {
				if r := recover(); r != nil {
					if v, ok := r.(js.Value); ok {
						reject.Invoke(v)
						return
					}
					if e, ok := r.(error); ok {
						reject.Invoke(jsError(e))
						return
					}
					reject.Invoke(jsError(errors.New("internal error")))
				}
			}()
			v, err := f()
			if err != nil {
				reject.Invoke(jsError(err))
				return
			}
			resolve.Invoke(v)
		}()
		return nil
	})
	return js.Global().Get("Promise").New(handler)
}

// await waits for v if it is a thenable, and returns its value.
func await(v js.Value) (js.Value, error) {
	if v.Type() != js.TypeObject || v.Get("then").Type() != js.TypeFunction {
		return v, nil
	}
	type result struct {
		v   js.Value
		err error
	}
	ch := make(chan result, 1)
	onOK := js.FuncOf(func(this js.Value, args []js.Value) any {
		var x js.Value
		if len(args) > 0 {
			x = args[0]
		}
		ch <- result{v: x}
		return nil
	})
	onErr := js.FuncOf(func(this js.Value, args []js.Value) any {
		msg := "promise rejected"
		if len(args) > 0 {
			if m := args[0].Get("message"); m.Type() == js.TypeString {
				msg = m.String()
			} else {
				msg = args[0].Call("toString").String()
			}
		}
		ch <- result{err: errors.New(msg)}
		return nil
	})
	defer onOK.Release()
	defer onErr.Release()
	v.Call("then", onOK, onErr)
	r := <-ch
	return r.v, r.err
}

type jsReader struct {
	read js.Value
	buf  []byte
	done bool
}

func (r *jsReader) Read(p []byte) (int, error) {
	for len(r.buf) == 0 {
		if r.done {
			return 0, io.EOF
		}
		res, err := await(r.read.Invoke())
		if err != nil {
			return 0, err
		}
		if res.Get("done").Truthy() {
			r.done = true
			continue
		}
		v := res.Get("value")
		n := v.Get("byteLength").Int()
		if n == 0 {
			continue
		}
		if cap(r.buf) < n {
			r.buf = make([]byte, n)
		}
		r.buf = r.buf[:n]
		js.CopyBytesToGo(r.buf, v)
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}

type jsWriter struct {
	write js.Value
	u8    js.Value
}

func (w *jsWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	// A new array every time: the sink may keep a reference to it.
	a := w.u8.New(len(p))
	js.CopyBytesToJS(a, p)
	if _, err := await(w.write.Invoke(a)); err != nil {
		return 0, err
	}
	return len(p), nil
}

func streams(opts js.Value) (io.Reader, *bufio.Writer, error) {
	read, write := opts.Get("read"), opts.Get("write")
	if read.Type() != js.TypeFunction || write.Type() != js.TypeFunction {
		return nil, nil, errors.New("read and write callbacks are required")
	}
	r := &jsReader{read: read}
	w := bufio.NewWriterSize(&jsWriter{write: write, u8: js.Global().Get("Uint8Array")}, 1<<20)
	return r, w, nil
}

func stringOpt(opts js.Value, name string) string {
	v := opts.Get(name)
	if v.Type() != js.TypeString {
		return ""
	}
	return v.String()
}

// encrypt({recipients: string, armor: bool, read, write}) => Promise<void>
func encrypt(this js.Value, args []js.Value) any {
	opts := js.Global().Get("Object").New()
	if len(args) == 1 && args[0].Type() == js.TypeObject {
		opts = args[0]
	}
	recipients := stringOpt(opts, "recipients")
	armored := opts.Get("armor").Truthy()
	return promise(func() error {
		rs, err := core.ParseRecipients(strings.NewReader(recipients))
		if err != nil {
			return err
		}
		r, w, err := streams(opts)
		if err != nil {
			return err
		}
		if err := core.Encrypt(w, r, rs, armored); err != nil {
			return err
		}
		return w.Flush()
	})
}

// decrypt({identities: string, read, write}) => Promise<void>
//
// On rejection, any output already written must be discarded.
func decrypt(this js.Value, args []js.Value) any {
	opts := js.Global().Get("Object").New()
	if len(args) == 1 && args[0].Type() == js.TypeObject {
		opts = args[0]
	}
	identities := stringOpt(opts, "identities")
	return promise(func() error {
		ids, err := core.ParseIdentities(strings.NewReader(identities))
		if err != nil {
			return err
		}
		r, w, err := streams(opts)
		if err != nil {
			return err
		}
		if err := core.Decrypt(w, r, ids); err != nil {
			return err
		}
		return w.Flush()
	})
}
