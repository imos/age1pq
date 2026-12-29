'use strict';
(() => {
  const $ = (id) => document.getElementById(id);
  const params = new URLSearchParams(location.search);
  const SLICE = 8 << 20;
  let busy = false;
  let lastCleanup = null;

  function setStatus(text, cls) {
    const s = $('status');
    s.textContent = text;
    s.className = cls || '';
  }
  function setMsg(id, text, cls) {
    const m = $(id);
    m.textContent = text;
    m.className = 'msg ' + (cls || '');
    return m;
  }
  function fmtBytes(n) {
    if (n < 1024) return n + ' B';
    const u = ['KiB', 'MiB', 'GiB', 'TiB'];
    let i = -1;
    do { n /= 1024; i++; } while (n >= 1024 && i < u.length - 1);
    return n.toFixed(1) + ' ' + u[i];
  }

  async function loadWasm() {
    const b64 = $('age1pq-wasm').textContent.trim();
    const bin = atob(b64);
    const gz = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) gz[i] = bin.charCodeAt(i);
    const stream = new Blob([gz]).stream().pipeThrough(new DecompressionStream('gzip'));
    const bytes = await new Response(stream).arrayBuffer();
    const ready = new Promise((r) => { window.age1pqReady = r; });
    const go = new Go();
    const { instance } = await WebAssembly.instantiate(bytes, go.importObject);
    go.run(instance);
    await ready;
  }

  // Readers produce {done, value} like ReadableStreamDefaultReader.read().
  // Blob.stream() fails on large Blobs in WebKit, so files are read in slices.
  function blobReader(blob, onProgress) {
    let off = 0;
    return async () => {
      if (off >= blob.size) return { done: true };
      const value = new Uint8Array(await blob.slice(off, off + SLICE).arrayBuffer());
      off += value.length;
      if (onProgress) onProgress(off, blob.size);
      return { done: false, value };
    };
  }
  function bytesReader(bytes) {
    let done = false;
    return async () => {
      if (done) return { done: true };
      done = true;
      return { done: false, value: bytes };
    };
  }

  class Cancelled extends Error {}

  function download(blob, name) {
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = name;
    a.textContent = 'Save ' + name + ' again';
    a.click();
    return { url, link: a };
  }

  function opfsWritable() {
    return !!(navigator.storage && navigator.storage.getDirectory &&
      window.FileSystemFileHandle && 'createWritable' in FileSystemFileHandle.prototype);
  }

  async function cleanupTemp() {
    if (lastCleanup) {
      const f = lastCleanup;
      lastCleanup = null;
      try { await f(); } catch (e) {}
    }
  }

  async function removeStaleTemp() {
    if (!opfsWritable()) return;
    try {
      const root = await navigator.storage.getDirectory();
      for await (const name of root.keys()) {
        if (name.startsWith('age1pq-tmp-')) await root.removeEntry(name);
      }
    } catch (e) {}
  }

  // An output sink receives the result chunk by chunk. Where the browser can
  // write to a file the user picks (Chrome, Edge), the result streams there.
  // Otherwise it streams into a temporary file in the origin private file
  // system and is then downloaded, or, as the last resort, it is kept in
  // memory and downloaded.
  async function openSink(name) {
    const mode = params.get('sink') || (window.showSaveFilePicker ? 'picker' : opfsWritable() ? 'opfs' : 'memory');
    if (mode === 'picker') {
      let handle;
      try {
        handle = await window.showSaveFilePicker({ suggestedName: name });
      } catch (e) {
        if (e && e.name === 'AbortError') throw new Cancelled('cancelled');
        throw e;
      }
      const w = await handle.createWritable();
      return {
        mode,
        write: (c) => w.write(c),
        close: async () => { await w.close(); return null; },
        abort: async () => { try { await w.abort(); } catch (e) {} },
      };
    }
    if (mode === 'opfs') {
      // The origin private file system is not available everywhere (for
      // example, on file:// pages in some browsers); fall back to memory.
      let root, fh, w;
      const tmp = 'age1pq-tmp-' + Date.now() + '-' + Math.random().toString(36).slice(2);
      try {
        root = await navigator.storage.getDirectory();
        fh = await root.getFileHandle(tmp, { create: true });
        w = await fh.createWritable();
      } catch (e) {
        return memorySinkForDownload(name);
      }
      const remove = () => root.removeEntry(tmp);
      return {
        mode,
        write: (c) => w.write(c),
        close: async () => {
          await w.close();
          const d = download(await fh.getFile(), name);
          lastCleanup = async () => { URL.revokeObjectURL(d.url); await remove(); };
          return d.link;
        },
        abort: async () => { try { await w.abort(); } catch (e) {} try { await remove(); } catch (e) {} },
      };
    }
    return memorySinkForDownload(name);
  }

  function memorySinkForDownload(name) {
    let parts = [];
    return {
      mode: 'memory',
      write: (c) => { parts.push(c); },
      close: async () => {
        const d = download(new Blob(parts), name);
        parts = [];
        lastCleanup = async () => { URL.revokeObjectURL(d.url); };
        return d.link;
      },
      abort: async () => { parts = []; },
    };
  }

  function memorySink() {
    const parts = [];
    return { write: (c) => { parts.push(c); }, parts };
  }
  async function joinParts(parts) {
    return new Uint8Array(await new Blob(parts).arrayBuffer());
  }

  function progressFn(id) {
    const p = $(id);
    p.hidden = false;
    p.value = 0;
    return (done, total) => { p.value = total ? done / total : 1; };
  }

  async function guarded(fn) {
    if (busy) return;
    busy = true;
    for (const b of ['keygen', 'enc-go', 'dec-go']) $(b).disabled = true;
    try {
      await fn();
    } finally {
      busy = false;
      for (const b of ['keygen', 'enc-go', 'dec-go']) $(b).disabled = false;
    }
  }

  function mode(name) {
    return document.querySelector('input[name="' + name + '"]:checked').value;
  }

  function wire() {
    for (const prefix of ['enc', 'dec']) {
      for (const r of document.querySelectorAll('input[name="' + prefix + '-mode"]')) {
        r.addEventListener('change', () => {
          const text = mode(prefix + '-mode') === 'text';
          $(prefix + '-file-box').hidden = text;
          $(prefix + '-text-box').hidden = !text;
          if (prefix === 'enc') $('enc-armor-box').hidden = text;
        });
      }
    }

    $('keygen').addEventListener('click', () => guarded(async () => {
      const k = await age1pq.generateKey();
      $('keygen-public').value = k.recipient;
      $('keygen-secret').value = k.file;
      $('keygen-out').hidden = false;
      const rec = $('enc-recipients');
      if (!rec.value.trim()) rec.value = k.recipient;
    }));
    $('keygen-save').addEventListener('click', () => {
      const text = $('keygen-secret').value;
      if (!text) return;
      const d = download(new Blob([text], { type: 'text/plain' }), 'age1pq-key.txt');
      setTimeout(() => URL.revokeObjectURL(d.url), 60000);
    });

    $('dec-identity-file').addEventListener('change', async (e) => {
      const f = e.target.files[0];
      if (f) $('dec-identities').value = await f.text();
    });

    $('enc-go').addEventListener('click', () => guarded(async () => {
      const msg = 'enc-msg';
      $('enc-text-out-box').hidden = true;
      const recipients = $('enc-recipients').value;
      const textMode = mode('enc-mode') === 'text';
      const file = $('enc-file').files[0];
      if (!textMode && !file) { setMsg(msg, 'Choose a file to encrypt.', 'err'); return; }
      try {
        // Check the recipients before asking where to save.
        await age1pq.encrypt({ recipients, read: async () => ({ done: true }), write: () => {} });
      } catch (e) { setMsg(msg, 'Recipients: ' + e.message, 'err'); return; }
      await cleanupTemp();
      if (textMode) {
        const sink = memorySink();
        await age1pq.encrypt({ recipients, armor: true, read: bytesReader(new TextEncoder().encode($('enc-text').value)), write: sink.write });
        $('enc-text-out').value = new TextDecoder().decode(await joinParts(sink.parts));
        $('enc-text-out-box').hidden = false;
        setMsg(msg, 'Encrypted.', 'ok');
        return;
      }
      const armor = $('enc-armor').checked;
      let sink;
      try { sink = await openSink(file.name + (armor ? '.age.txt' : '.age')); } catch (e) {
        setMsg(msg, e instanceof Cancelled ? 'Cancelled.' : 'Cannot save: ' + e.message, e instanceof Cancelled ? '' : 'err');
        return;
      }
      setMsg(msg, 'Encrypting ' + fmtBytes(file.size) + '…');
      const t0 = performance.now();
      try {
        await age1pq.encrypt({ recipients, armor, read: blobReader(file, progressFn('enc-progress')), write: sink.write });
      } catch (e) {
        await sink.abort();
        setMsg(msg, 'Encryption failed: ' + e.message, 'err');
        return;
      }
      const link = await sink.close();
      const m = setMsg(msg, 'Encrypted ' + fmtBytes(file.size) + ' in ' + ((performance.now() - t0) / 1000).toFixed(1) + ' s. ', 'ok');
      if (link) m.appendChild(link);
    }));

    $('dec-go').addEventListener('click', () => guarded(async () => {
      const msg = 'dec-msg';
      $('dec-text-out-box').hidden = true;
      const identities = $('dec-identities').value;
      const textMode = mode('dec-mode') === 'text';
      const file = $('dec-file').files[0];
      if (!textMode && !file) { setMsg(msg, 'Choose a file to decrypt.', 'err'); return; }
      try {
        await age1pq.recipientsOf(identities);
      } catch (e) { setMsg(msg, 'Secret key: ' + e.message, 'err'); return; }
      await cleanupTemp();
      if (textMode) {
        const sink = memorySink();
        try {
          await age1pq.decrypt({ identities, read: bytesReader(new TextEncoder().encode($('dec-text').value)), write: sink.write });
        } catch (e) { setMsg(msg, 'Decryption failed: ' + e.message, 'err'); return; }
        $('dec-text-out').value = new TextDecoder().decode(await joinParts(sink.parts));
        $('dec-text-out-box').hidden = false;
        setMsg(msg, 'Decrypted.', 'ok');
        return;
      }
      let name = file.name.replace(/\.age(\.txt)?$/, '');
      if (name === file.name || name === '') name = file.name + '.decrypted';
      let sink;
      try { sink = await openSink(name); } catch (e) {
        setMsg(msg, e instanceof Cancelled ? 'Cancelled.' : 'Cannot save: ' + e.message, e instanceof Cancelled ? '' : 'err');
        return;
      }
      setMsg(msg, 'Decrypting ' + fmtBytes(file.size) + '…');
      const t0 = performance.now();
      try {
        await age1pq.decrypt({ identities, read: blobReader(file, progressFn('dec-progress')), write: sink.write });
      } catch (e) {
        // Discard any partial output.
        await sink.abort();
        setMsg(msg, 'Decryption failed: ' + e.message, 'err');
        return;
      }
      const link = await sink.close();
      const m = setMsg(msg, 'Decrypted ' + fmtBytes(file.size) + ' in ' + ((performance.now() - t0) / 1000).toFixed(1) + ' s. ', 'ok');
      if (link) m.appendChild(link);
    }));
  }

  (async () => {
    try {
      wire();
      await removeStaleTemp();
      await loadWasm();
      for (const b of ['keygen', 'enc-go', 'dec-go']) $(b).disabled = false;
      setStatus('Ready. Nothing you enter here is sent anywhere.', 'ok');
      document.body.dataset.ready = '1';
    } catch (e) {
      setStatus('Failed to start: ' + e.message, 'err');
    }
  })();
})();
