// Stage 1 benchmark: encrypt N MiB of generated data to an in-memory Blob,
// then decrypt the Blob, with the browser build of age1pq. The result is
// shown on the page, stored in window.benchResult, and POSTed to ./result
// when the page is served by a server that accepts it.
(async () => {
  const log = (s) => { document.getElementById('log').textContent += s + '\n'; };
  const params = new URLSearchParams(location.search);
  const mb = Number(params.get('mb') || 100);
  const result = { mb, userAgent: navigator.userAgent };
  try {
    const ready = new Promise((r) => { window.age1pqReady = r; });
    const go = new Go();
    const t0 = performance.now();
    const bytes = await (await fetch('age1pq.wasm')).arrayBuffer();
    const { instance } = await WebAssembly.instantiate(bytes, go.importObject);
    go.run(instance);
    await ready;
    result.loadMs = performance.now() - t0;
    log(`loaded in ${result.loadMs.toFixed(0)} ms, version ${age1pq.version}`);

    const tk = performance.now();
    const key = await age1pq.generateKey();
    result.keygenMs = performance.now() - tk;

    const CHUNK = 1 << 20;
    const chunk = new Uint8Array(CHUNK);
    for (let i = 0; i < CHUNK; i += 65536) crypto.getRandomValues(chunk.subarray(i, i + 65536));
    const total = mb * CHUNK;

    let sent = 0;
    const parts = [];
    const te = performance.now();
    await age1pq.encrypt({
      recipients: key.recipient,
      read: async () => {
        if (sent >= total) return { done: true };
        sent += CHUNK;
        return { done: false, value: chunk };
      },
      write: (c) => { parts.push(c); },
    });
    const blob = new Blob(parts);
    parts.length = 0;
    result.encryptMs = performance.now() - te;
    result.ciphertextBytes = blob.size;
    log(`encrypt ${mb} MiB: ${(result.encryptMs / 1000).toFixed(2)} s`);

    let got = 0, firstOk = null;
    // Blob.stream() fails for large Blobs in WebKit ("The I/O read operation
    // failed."), while slice().arrayBuffer() works, so read in slices.
    const SLICE = 8 << 20;
    let off = 0;
    const read = async () => {
      if (off >= blob.size) return { done: true };
      const value = new Uint8Array(await blob.slice(off, off + SLICE).arrayBuffer());
      off += value.length;
      return { done: false, value };
    };
    const td = performance.now();
    await age1pq.decrypt({
      identities: key.identity,
      read,
      write: (c) => {
        if (firstOk === null && c.length >= 4096) {
          firstOk = c.subarray(0, 4096).every((v, i) => v === chunk[i]);
        }
        got += c.length;
      },
    });
    result.decryptMs = performance.now() - td;
    result.plaintextOk = got === total && firstOk === true;
    log(`decrypt ${mb} MiB: ${(result.decryptMs / 1000).toFixed(2)} s, ok=${result.plaintextOk}`);
  } catch (e) {
    result.error = String(e && e.message || e);
    log('error: ' + result.error);
  }
  if (performance.memory) result.jsHeapUsed = performance.memory.usedJSHeapSize;
  window.benchResult = result;
  try { await fetch('result', { method: 'POST', body: JSON.stringify(result) }); } catch (e) {}
})();
