'use strict';
(() => {
  const $ = (id) => document.getElementById(id);
  const params = new URLSearchParams(location.search);
  const SLICE = 8 << 20;
  const actions = ['keygen', 'enc-go', 'dec-go', 'temp-delete'];
  let busy = false;
  let lastDownload = null;
  const tempFiles = new Map();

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
    a.textContent = name + ' をもう一度保存';
    try { a.click(); } catch (e) { URL.revokeObjectURL(url); throw e; }
    return { url, link: a };
  }

  function opfsWritable() {
    return !!(navigator.storage && navigator.storage.getDirectory &&
      window.FileSystemFileHandle && 'createWritable' in FileSystemFileHandle.prototype);
  }

  function forgetDownload() {
    if (!lastDownload) return;
    URL.revokeObjectURL(lastDownload.url);
    lastDownload.link.remove();
    lastDownload = null;
  }

  // Keep failed removals for retry, including files left by an aborted save
  // or a previous visit. A failed delete must not break the save-again link.
  async function removeTempFiles() {
    for (const [name, root] of tempFiles) {
      try { await root.removeEntry(name); } catch (e) {
        if (e.name !== 'NotFoundError') continue;
      }
      tempFiles.delete(name);
      if (lastDownload?.temp === name) forgetDownload();
    }
    $('temp').hidden = !tempFiles.size;
    $('temp-info').hidden = !lastDownload?.temp;
    $('temp-error').hidden = !tempFiles.size;
  }

  async function removeStaleTemp() {
    if (!opfsWritable()) return;
    try {
      const root = await navigator.storage.getDirectory();
      for await (const name of root.keys()) {
        if (name.startsWith('age1pq-tmp-')) tempFiles.set(name, root);
      }
    } catch (e) { /* OPFS can be unavailable on file:// pages. */ }
    await removeTempFiles();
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
        tempFiles.set(tmp, root);
        w = await fh.createWritable();
      } catch (e) {
        if (fh) await removeTempFiles();
        return memorySinkForDownload(name);
      }
      return {
        mode,
        write: (c) => w.write(c),
        close: async () => {
          await w.close();
          lastDownload = download(await fh.getFile(), name);
          lastDownload.temp = tmp;
          return lastDownload.link;
        },
        abort: async () => {
          try { await w.abort(); } catch (e) { /* Already closed or errored. */ }
          await removeTempFiles();
        },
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
        lastDownload = download(new Blob(parts), name);
        parts = [];
        return lastDownload.link;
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

  async function saveFile(prefix, file, name, options) {
    const msg = prefix + '-msg';
    const verb = prefix === 'enc' ? '暗号化' : '復号';
    const run = prefix === 'enc' ? age1pq.encrypt : age1pq.decrypt;
    $(prefix + '-progress').hidden = true;
    $(msg).after($('temp'));
    let sink;
    try { sink = await openSink(name); } catch (e) {
      setMsg(msg, e instanceof Cancelled ? '取りやめました。' : '保存できません：' + e.message, e instanceof Cancelled ? '' : 'err');
      return;
    }
    setMsg(msg, fmtBytes(file.size) + 'を' + verb + 'しています…');
    const t0 = performance.now();
    let saving = false;
    try {
      await run({ ...options, read: blobReader(file, progressFn(prefix + '-progress')), write: sink.write });
      saving = true;
      const link = await sink.close();
      const m = setMsg(msg, fmtBytes(file.size) + 'を' + ((performance.now() - t0) / 1000).toFixed(1) + '秒で' + verb + 'しました。', 'ok');
      if (link) m.appendChild(link);
      if (sink.mode === 'opfs') {
        const result = prefix === 'enc' ? '暗号化したファイル' : '復号した平文';
        $('temp-info').textContent = result + 'をブラウザー内（OPFS）に一時保存しました。タブを閉じても残ることがあるので、ダウンロードが終わったら削除してください。';
        $('temp-info').hidden = false;
        $('temp').hidden = false;
      }
    } catch (e) {
      await sink.abort();
      $(prefix + '-progress').hidden = true;
      const error = saving ? '保存に失敗しました。もう一度「' + verb + 'する」を押してください。' : verb + 'に失敗しました：';
      setMsg(msg, error + e.message, 'err');
    }
  }

  async function guarded(fn) {
    if (busy) return;
    busy = true;
    for (const b of actions) $(b).disabled = true;
    try {
      await fn();
    } finally {
      busy = false;
      for (const b of actions) $(b).disabled = false;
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

    $('temp-delete').addEventListener('click', () => guarded(removeTempFiles));
    const rec = $('enc-recipients');
    let autoRecipient = '';
    rec.addEventListener('input', () => {
      autoRecipient = '';
      $('kept-recipients').hidden = true;
    });
    $('keygen').addEventListener('click', () => guarded(async () => {
      if ($('keygen-secret').value && !window.confirm('前の秘密鍵は保存しましたか？ 鍵を作り直すと、前の秘密鍵はこの画面から消えます。')) return;
      const k = await age1pq.generateKey();
      $('keygen-public').value = k.recipient;
      $('keygen-secret').value = k.file;
      $('keygen-out').hidden = false;
      const fill = !rec.value.trim() || rec.value === autoRecipient;
      if (fill) {
        rec.value = k.recipient;
        autoRecipient = k.recipient;
      }
      $('kept-recipients').hidden = fill;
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
      if (!textMode && !file) { setMsg(msg, '暗号化するファイルを選んでください。', 'err'); return; }
      try {
        // Check the recipients before asking where to save.
        await age1pq.encrypt({ recipients, read: async () => ({ done: true }), write: () => {} });
      } catch (e) { setMsg(msg, '宛先の公開鍵：' + e.message, 'err'); return; }
      forgetDownload();
      await removeTempFiles();
      if (textMode) {
        const sink = memorySink();
        await age1pq.encrypt({ recipients, armor: true, read: bytesReader(new TextEncoder().encode($('enc-text').value)), write: sink.write });
        $('enc-text-out').value = new TextDecoder().decode(await joinParts(sink.parts));
        $('enc-text-out-box').hidden = false;
        setMsg(msg, '暗号化しました。', 'ok');
        return;
      }
      const armor = $('enc-armor').checked;
      await saveFile('enc', file, file.name + (armor ? '.age.txt' : '.age'), { recipients, armor });
    }));

    $('dec-go').addEventListener('click', () => guarded(async () => {
      const msg = 'dec-msg';
      $('dec-text-out-box').hidden = true;
      const identities = $('dec-identities').value;
      const textMode = mode('dec-mode') === 'text';
      const file = $('dec-file').files[0];
      if (!textMode && !file) { setMsg(msg, '復号するファイルを選んでください。', 'err'); return; }
      try {
        await age1pq.recipientsOf(identities);
      } catch (e) { setMsg(msg, '秘密鍵：' + e.message, 'err'); return; }
      forgetDownload();
      await removeTempFiles();
      if (textMode) {
        const sink = memorySink();
        try {
          await age1pq.decrypt({ identities, read: bytesReader(new TextEncoder().encode($('dec-text').value)), write: sink.write });
        } catch (e) { setMsg(msg, '復号に失敗しました：' + e.message, 'err'); return; }
        $('dec-text-out').value = new TextDecoder().decode(await joinParts(sink.parts));
        $('dec-text-out-box').hidden = false;
        setMsg(msg, '復号しました。', 'ok');
        return;
      }
      let name = file.name.replace(/\.age(\.txt)?$/, '');
      if (name === file.name || name === '') name = file.name + '.decrypted';
      await saveFile('dec', file, name, { identities });
    }));
  }

  (async () => {
    try {
      wire();
      await removeStaleTemp();
      await loadWasm();
      for (const b of actions) $(b).disabled = false;
      setStatus('準備ができました。', 'ok');
      document.body.dataset.ready = '1';
    } catch (e) {
      setStatus('起動に失敗しました：' + e.message, 'err');
    }
  })();
})();
