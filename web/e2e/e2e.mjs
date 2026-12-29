// End-to-end test of the single-file web page in real browsers, driven by
// Playwright, with the CLI on the other side. Not run in CI.
//
//   cd web/e2e && npm install playwright
//   node e2e.mjs PAGE.html AGE1PQ_CLI WORKDIR browser[:sink]...
//
// browser is chrome (installed Google Chrome with a fresh temporary
// profile), chromium, firefox or webkit; sink forces the output path of the
// page (opfs or memory). Chrome's save file picker cannot be automated, so
// Chrome is tested with the opfs and memory sinks.
//
// Optional: AGE=path/to/age RAGE=path/to/rage also checks files made by them.
import http from 'node:http';
import { execFileSync } from 'node:child_process';
import { readFileSync, writeFileSync, mkdirSync, statSync } from 'node:fs';
import { randomBytes, createHash } from 'node:crypto';
import path from 'node:path';
import { chromium, firefox, webkit } from 'playwright';

const [pagePath, cli, work, ...targets] = process.argv.slice(2);
mkdirSync(work, { recursive: true });
const sha = (b) => createHash('sha256').update(b).digest('hex').slice(0, 16);
const sh = (bin, args, input) => execFileSync(bin, args, { input, maxBuffer: 1 << 30, stdio: ['pipe', 'pipe', 'pipe'] });
let failures = 0;
let retries = 0;
const check = (ok, what) => { console.log((ok ? 'ok   ' : 'FAIL ') + what); if (!ok) failures++; };

// Serve the page like GitHub Pages would.
const html = readFileSync(pagePath);
const server = http.createServer((req, res) => { res.writeHead(200, { 'content-type': 'text/html' }); res.end(html); });
await new Promise((r) => server.listen(0, '127.0.0.1', r));
const httpURL = `http://127.0.0.1:${server.address().port}/index.html`;
const fileURL = 'file://' + path.resolve(pagePath);

// Inputs: a small file and a multi-chunk one.
const small = path.join(work, 'small.bin');
writeFileSync(small, randomBytes(1000));
const big = path.join(work, 'big.bin');
writeFileSync(big, randomBytes(Number(process.env.BIG_MB || 20) << 20));

// Sizes around the boundaries of age chunks (64 KiB), the page's output
// buffer (1 MiB) and its input slices (8 MiB).
const K = 64 << 10, M = 1 << 20;
const boundaries = [0, 1, K - 1, K, K + 1, 2 * K, M, M + 1, 8 * M - 1, 8 * M, 8 * M + 1].map((n) => {
  const p = path.join(work, `edge-${n}.bin`);
  writeFileSync(p, randomBytes(n));
  return p;
});

for (const target of targets) {
  const [name, sink] = target.split(':');
  const launcher = { chrome: chromium, chromium, firefox, webkit }[name];
  const browser = await launcher.launch(name === 'chrome' ? { channel: 'chrome' } : {});
  for (const base of [httpURL, fileURL]) {
    const label = `${name}${sink ? ':' + sink : ''} ${base.startsWith('file') ? 'file://' : 'http'}`;
    const ctx = await browser.newContext({ acceptDownloads: true });
    const page = await ctx.newPage();
    const requests = [];
    page.on('request', (r) => requests.push(r.url()));
    const errors = [];
    page.on('pageerror', (e) => errors.push(String(e)));
    await page.goto(base + (sink ? '?sink=' + sink : ''));
    await page.waitForSelector('body[data-ready="1"]', { timeout: 60000 });

    // Generate a key in the page.
    await page.click('#keygen');
    await page.waitForFunction(() => document.getElementById('keygen-secret').value);
    const secret = await page.inputValue('#keygen-secret');
    const recipient = await page.inputValue('#keygen-public');
    const keyFile = path.join(work, 'browser-key.txt');
    writeFileSync(keyFile, secret);
    check(sh(cli, ['keygen', '-y', keyFile]).toString().trim() === recipient, `${label}: page key matches CLI keygen -y`);

    const runFile = async (prefix, file) => {
      await page.setInputFiles(`#${prefix}-file`, file);
      const failed = page.waitForFunction((id) => /失敗|できません/.test(document.getElementById(id).textContent), `${prefix}-msg`, { timeout: 300000 })
        .then(async () => { throw new Error(await page.textContent(`#${prefix}-msg`)); });
      const dl = page.waitForEvent('download', { timeout: 300000 });
      await page.click(`#${prefix}-go`);
      // Chrome sometimes drops one of many quick automatic downloads; then
      // the "save again" link in the message (a real click) is used.
      const timeout = new Promise((_, rej) => setTimeout(() => rej(new Error('timeout')), Number(process.env.STEP_TIMEOUT_MS || 60000)));
      timeout.catch(() => {});
      let d;
      try {
        d = await Promise.race([dl, failed, timeout]);
      } catch (e) {
        if (e.message !== 'timeout') throw e;
        await page.waitForFunction((id) => /しました/.test(document.getElementById(id).textContent), `${prefix}-msg`, { timeout: 600000 });
        d = await Promise.race([dl, new Promise((r) => setTimeout(r, 2000))]);
      }
      if (!d) {
        retries++;
        [d] = await Promise.all([page.waitForEvent('download', { timeout: 60000 }), page.click(`#${prefix}-msg a`)]);
      }
      failed.catch(() => {});
      dl.catch(() => {});
      const _dl = d;
      const out = path.join(work, `${prefix}-${name}-${Date.now()}`);
      await _dl.saveAs(out);
      return out;
    };

    // Browser encrypts, CLI decrypts (binary and armored).
    for (const [file, armor] of [[small, false], [big, false], [big, true]]) {
      await page.setChecked('#enc-armor', armor);
      const enc = await runFile('enc', file);
      const decPath = enc + '.dec';
      sh(cli, ['-d', '-i', keyFile, '-o', decPath, enc]);
      check(sha(readFileSync(decPath)) === sha(readFileSync(file)), `${label}: page encrypt ${path.basename(file)} armor=${armor} -> CLI decrypt`);
      for (const [tool, bin] of [['age', process.env.AGE], ['rage', process.env.RAGE]]) {
        if (!bin) continue;
        const p = enc + '.' + tool;
        sh(bin, ['-d', '-i', keyFile, '-o', p, enc]);
        check(sha(readFileSync(p)) === sha(readFileSync(file)), `${label}: page encrypt ${path.basename(file)} armor=${armor} -> ${tool} decrypt`);
      }
    }

    // Boundary sizes, both ways.
    await page.setChecked('#enc-armor', false);
    await page.fill('#dec-identities', secret);
    let edgeOK = 0;
    for (const file of boundaries) {
      const enc = await runFile('enc', file);
      const back = enc + '.dec';
      sh(cli, ['-d', '-i', keyFile, '-o', back, enc]);
      const cliEnc = file + '.cli.age';
      sh(cli, ['-r', recipient, '-o', cliEnc, file]);
      const dec = await runFile('dec', cliEnc);
      const want = sha(readFileSync(file));
      if (sha(readFileSync(back)) === want && sha(readFileSync(dec)) === want) edgeOK++;
      else console.log('     mismatch at ' + path.basename(file));
    }
    check(edgeOK === boundaries.length, `${label}: ${edgeOK}/${boundaries.length} boundary sizes round-trip both ways`);

    // CLI (and age, rage) encrypt, browser decrypts.
    await page.fill('#dec-identities', secret);
    const makers = [['age1pq', cli]];
    if (process.env.AGE) makers.push(['age', process.env.AGE]);
    if (process.env.RAGE) makers.push(['rage', process.env.RAGE]);
    for (const [maker, bin] of makers) {
      const enc = path.join(work, `cli-${maker}.age`);
      sh(bin, ['-r', recipient, '-o', enc, big]);
      const dec = await runFile('dec', enc);
      check(sha(readFileSync(dec)) === sha(readFileSync(big)), `${label}: ${maker} encrypt -> page decrypt`);
    }

    // Wrong key: an error and no download.
    const other = path.join(work, 'other-key.txt');
    try { execFileSync('rm', ['-f', other]); } catch {}
    sh(cli, ['keygen', '-o', other]);
    await page.fill('#dec-identities', readFileSync(other, 'utf8'));
    await page.setInputFiles('#dec-file', path.join(work, 'cli-age1pq.age'));
    let downloaded = false;
    const onDl = () => { downloaded = true; };
    page.on('download', onDl);
    await page.click('#dec-go');
    await page.waitForFunction(() => /失敗/.test(document.getElementById('dec-msg').textContent));
    await page.waitForTimeout(500);
    page.off('download', onDl);
    check(!downloaded, `${label}: wrong key gives an error and no download (${await page.textContent('#dec-msg')})`);

    // Text mode both ways.
    await page.click('label:has(> input[name="enc-mode"][value="text"])');
    await page.fill('#enc-recipients', recipient);
    await page.fill('#enc-text', 'こんにちは, age1pq\n');
    await page.click('#enc-go');
    await page.waitForFunction(() => document.getElementById('enc-text-out').value);
    const armored = await page.inputValue('#enc-text-out');
    check(sh(cli, ['-d', '-i', keyFile], armored).toString() === 'こんにちは, age1pq\n', `${label}: page text encrypt -> CLI decrypt`);
    const fromCli = sh(cli, ['-a', '-r', recipient], 'from the CLI').toString();
    await page.click('label:has(> input[name="dec-mode"][value="text"])');
    await page.fill('#dec-identities', secret);
    await page.fill('#dec-text', fromCli);
    await page.click('#dec-go');
    await page.waitForFunction(() => document.getElementById('dec-text-out').value);
    check(await page.inputValue('#dec-text-out') === 'from the CLI', `${label}: CLI armored -> page text decrypt`);

    // The page must not be able to reach the network.
    const blocked = await page.evaluate(async () => {
      try { await fetch('https://example.com/'); return false; } catch { return true; }
    });
    check(blocked, `${label}: fetch() is blocked by the Content-Security-Policy`);
    const external = requests.filter((u) => !u.startsWith(base.split('?')[0].replace(/index\.html$/, '')) && !u.startsWith('blob:') && !u.startsWith('data:'));
    check(external.length === 0, `${label}: no requests besides the page itself (${requests.length} total${external.length ? ': ' + external.join(' ') : ''})`);
    check(errors.length === 0, `${label}: no page errors ${errors.join(' ')}`);
    await ctx.close();
  }
  await browser.close();
}
server.close();
console.log(`downloads taken from the save-again link: ${retries}`);
console.log(failures ? `${failures} FAILED` : 'all passed');
process.exitCode = failures ? 1 : 0;
