// node capture.mjs --out NEW_DIRECTORY [--expect-motion] [--sequence]
// Requires playwright-core, Chrome, ffmpeg (libx264 + zscale) and ffprobe.
import { createServer } from 'node:http';
import { readFile, mkdir, mkdtemp, rm, writeFile, copyFile, realpath } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { dirname, extname, join, resolve, relative, isAbsolute } from 'node:path';
import { fileURLToPath } from 'node:url';
import { createHash } from 'node:crypto';
import { spawn } from 'node:child_process';

const root = dirname(fileURLToPath(import.meta.url));
const args = process.argv.slice(2);
function usage() { throw new Error('Usage: node capture.mjs --out NEW_DIRECTORY [--root DIRECTORY] [--scene lens|station|relative-page.html] [--compare] [--expect-motion] [--sequence] [--width EVEN] [--height EVEN] [--timeout-ms N]'); }
function option(name, fallback) { const i = args.indexOf(name); if (i < 0) return fallback; if (!args[i + 1] || args[i + 1].startsWith('--') || args.lastIndexOf(name) !== i) usage(); return args[i + 1]; }
for (let i = 0; i < args.length; i++) { if (['--expect-motion', '--sequence', '--compare', '--samples', '--shafts'].includes(args[i])) continue; if (['--out', '--width', '--height', '--timeout-ms', '--scene', '--root'].includes(args[i])) { i++; continue; } usage(); }
const outArg = option('--out'); if (!outArg) usage();
const out = resolve(outArg), width = Number(option('--width', '1280')), height = Number(option('--height', '720'));
const timeout = Number(option('--timeout-ms', '900000'));
const sceneName = option('--scene', 'lens');
const serveRoot = await realpath(resolve(option('--root', root)));
const scenePage = sceneName === 'lens' ? 'index.html' : sceneName === 'station' ? 'station.html' : sceneName;
if (!/^[a-zA-Z0-9_./-]+\.html$/.test(scenePage) || scenePage.startsWith('/') || scenePage.split('/').includes('..')) usage();
if (![width, height].every(n => Number.isInteger(n) && n >= 64 && n <= 3840 && n % 2 === 0) || !Number.isInteger(timeout) || timeout < 1000 || timeout > 3600000) usage();
const require = createRequire(join(process.cwd(), 'package.json'));
let chromium;
try { ({ chromium } = require('playwright-core')); } catch {
  try { ({ chromium } = createRequire(new URL('../../../../../../app/package.json', import.meta.url))('playwright-core')); }
  catch { throw new Error('Install playwright-core in the working project: npm install --save-dev playwright-core'); }
}
function command(exe, argv, limit) {
  return new Promise((done, reject) => {
    const child = spawn(exe, argv, { windowsHide: true }); let stdout = '', stderr = '', timedOut = false;
    const timer = setTimeout(() => { timedOut = true; child.kill(); }, limit);
    child.stdout.on('data', b => { stdout = (stdout + b).slice(-100000); });
    child.stderr.on('data', b => { stderr = (stderr + b).slice(-100000); });
    child.on('error', e => { clearTimeout(timer); reject(new Error(`${exe}: ${e.message}`)); });
    child.on('close', code => { clearTimeout(timer); if (timedOut || code !== 0) reject(new Error(`${exe} ${timedOut ? 'timed out' : `exited ${code}`}: ${stderr.slice(-2000)}`)); else done(stdout); });
  });
}
const types = { '.html': 'text/html', '.mjs': 'text/javascript', '.js': 'text/javascript', '.json': 'application/json', '.wasm': 'application/wasm' };
const server = createServer(async (req, res) => {
  try { const name = decodeURIComponent(new URL(req.url, 'http://localhost').pathname).replace(/^\//, '') || 'index.html';
    if (name === 'favicon.ico') { res.writeHead(204); return res.end(); }
    if (name.includes('..') || name.includes('\\')) throw new Error('Invalid path');
    const path = await realpath(join(serveRoot, name)), rel = relative(serveRoot, path);
    if (rel.startsWith('..') || isAbsolute(rel)) throw new Error('Path outside root');
    const data = await readFile(path); res.writeHead(200, { 'content-type': types[extname(name)] || 'application/octet-stream' }); res.end(data);
  } catch { res.writeHead(404); res.end(); }
});
let browser, temp, created = false, completed = false;
const started = Date.now();
const remaining = () => { const n = timeout - (Date.now() - started); if (n <= 0) throw new Error('Capture timed out'); return n; };
try {
  await mkdir(out); created = true; // Exclusive: never replace an existing delivery.
  temp = await mkdtemp(join(tmpdir(), 'atlas-cinematic-'));
  await new Promise(done => server.listen(0, '127.0.0.1', done));
  const executablePath = process.env.CHROME_PATH || (process.platform === 'win32' ? 'C:/Program Files/Google/Chrome/Application/chrome.exe' : undefined);
  browser = await chromium.launch({ executablePath, headless: true, timeout: Math.min(30000, remaining()), args: ['--use-angle=swiftshader', '--enable-unsafe-swiftshader'] });
  const page = await browser.newPage({ viewport: { width, height }, deviceScaleFactor: 1 });
  page.setDefaultTimeout(Math.min(30000, remaining()));
  const errors = [], blocked = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
  await page.route('**/*', route => { const u = new URL(route.request().url()); if (u.hostname !== '127.0.0.1' || u.port !== String(server.address().port)) { blocked.push(u.origin); return route.abort(); } return route.continue(); });
  const response = await page.goto(`http://127.0.0.1:${server.address().port}/${scenePage}`, { waitUntil: 'networkidle', timeout: Math.min(30000, remaining()) });
  if (!response?.ok()) throw new Error(`Scene page ${scenePage} returned ${response?.status() ?? 'no response'}`);
  await page.waitForFunction(() => window.__atlas3d && window.__cinematic);
  await page.evaluate(() => window.__atlas3d.ready);
  if (args.includes('--compare') && !await page.evaluate(() => typeof window.__cinematicCompare?.status === 'function')) throw new Error('Comparison requires window.__cinematicCompare.status() and __atlas3d.setState({pass,view,t})');
  const timing = await page.evaluate(() => ({ duration: window.__cinematic.duration, fps: window.__cinematic.fps }));
  const { duration, fps } = timing;
  if (!Number.isFinite(duration) || duration <= 0 || !Number.isInteger(fps) || fps < 1 || fps > 120 || !Number.isInteger(duration * fps) || duration * fps > 18000) throw new Error(`Invalid scene timing: ${JSON.stringify(timing)}`);
  const count = duration * fps;
  async function capture(view, t, file, pass, bloom, shafts) {
    remaining(); const renderStart = performance.now();
    const qa = await page.evaluate(({ view, t, pass, bloom, shafts }) => window.__atlas3d.setState({ view, t, ...(pass ? { pass } : {}), ...(bloom === undefined ? {} : { bloom }), ...(shafts === undefined ? {} : { shafts }) }), { view, t, pass, bloom, shafts });
    const qaRenderMs = performance.now() - renderStart;
    const png = await page.screenshot({ timeout: Math.min(30000, remaining()) });
    const pixels = await page.evaluate(async b64 => {
      const raw = Uint8Array.from(atob(b64), c => c.charCodeAt(0)); const image = await createImageBitmap(new Blob([raw], { type: 'image/png' }));
      const c = document.createElement('canvas'); c.width = 128; c.height = 72; const ctx = c.getContext('2d'); ctx.drawImage(image, 0, 0, c.width, c.height);
      const p = ctx.getImageData(0, 0, c.width, c.height).data, lum = []; let sum = 0, sum2 = 0;
      for (let i = 0; i < p.length; i += 4) { const l = Math.round(.2126*p[i]+.7152*p[i+1]+.0722*p[i+2]); lum.push(l); sum += l; sum2 += l*l; }
      return { lum, mean: sum/lum.length, std: Math.sqrt(Math.max(0, sum2/lum.length-(sum/lum.length)**2)) };
    }, png.toString('base64'));
    if (!qa.ok || pixels.std < 3) throw new Error(`Frame ${file}: blank or QA failed: ${JSON.stringify({ qa, std: pixels.std })}`);
    await writeFile(file, png, { flag: 'wx' });
    return { hash: createHash('sha256').update(png).digest('hex'), mean: pixels.mean, std: pixels.std, qaRenderMs, lum: pixels.lum, qa };
  }
  const wide = await capture('wide', 0, join(out, 'wide.png'));
  const repeat = await capture('wide', 0, join(temp, 'repeat.png'));
  const detail = await capture('detail', 0, join(out, 'detail.png'));
  if (wide.hash !== repeat.hash) throw new Error('Same-time capture differs');
  const diff = (a, b) => a.lum.reduce((n, v, i) => n + Math.abs(v - b.lum[i]), 0) / a.lum.length;
  if (diff(wide, detail) < .1) throw new Error('Wide and detail compositions are indistinguishable');
  if (args.includes('--compare')) {
    const comparisons = [];
    for (const pass of ['clay', 'material', 'final']) {
      const result = await capture('wide', 0, join(out, `${pass}.png`), pass);
      const metadata = await page.evaluate(() => window.__cinematicCompare.status());
      if (!metadata || metadata.pass !== pass || !Number.isFinite(metadata.seed) || metadata.time !== 0 || metadata.view !== 'wide' || !metadata.camera || !metadata.geometry) throw new Error(`Invalid comparison metadata for ${pass}`);
      comparisons.push({ pass, ...result, metadata });
    }
    const [a, b, c] = comparisons;
    const invariant = x => JSON.stringify({ seed: x.metadata.seed, time: x.metadata.time, view: x.metadata.view, camera: x.metadata.camera, geometry: x.metadata.geometry });
    if (invariant(a) !== invariant(b) || invariant(b) !== invariant(c)) throw new Error('Comparison changed seed, time, camera or scene geometry');
    const deltas = [diff(a, b), diff(b, c)];
    if (deltas.some(d => d < .1)) throw new Error(`Comparison passes are visually indistinguishable: ${deltas}`);
    if (errors.length || blocked.length) throw new Error(`Browser errors: ${errors.join('; ')}; blocked external requests: ${blocked.join(', ')}`);
    const strip = ({ lum, ...rest }) => rest;
    let bloomComparison;
    if (typeof c.metadata.bloom === 'boolean') {
      const off = await capture('wide', 0, join(out, 'final-bloom-off.png'), 'final', false);
      const offMeta = await page.evaluate(() => window.__cinematicCompare.status());
      const on = await capture('wide', 0, join(out, 'final-bloom-on.png'), 'final', true);
      const onMeta = await page.evaluate(() => window.__cinematicCompare.status());
      if (offMeta.bloom !== false || onMeta.bloom !== true || invariant({metadata:offMeta}) !== invariant({metadata:onMeta})) throw new Error('Bloom comparison changed scene or camera');
      if (onMeta.hdrPeak !== undefined && (!Number.isFinite(onMeta.hdrPeak) || onMeta.hdrPeak <= 1)) throw new Error('HDR target did not contain a value above 1');
      bloomComparison = { delta: diff(off,on), off: strip(off), on: strip(on) };
      if (bloomComparison.delta < .005) throw new Error('Bloom had no observable effect');
    }
    if (errors.length || blocked.length) throw new Error(`Browser errors: ${errors.join('; ')}; blocked external requests: ${blocked.join(', ')}`);
    let shaftComparison;
    if (args.includes('--shafts')) {
      if (!await page.evaluate(() => typeof window.__millDebug?.occlude === 'function')) throw new Error('Scene does not support sun occlusion test');
      const off = await capture('wide',0,join(out,'shafts-off.png'),'final',true,false);
      const on = await capture('wide',0,join(out,'shafts-on.png'),'final',true,true);
      await page.evaluate(() => window.__millDebug.occlude(true));
      const blockedOff = await capture('wide',0,join(out,'shafts-blocked-off.png'),'final',true,false);
      const blockedOn = await capture('wide',0,join(out,'shafts-blocked-on.png'),'final',true,true);
      await page.evaluate(() => window.__millDebug.occlude(false));
      shaftComparison={visibleDelta:diff(off,on),blockedDelta:diff(blockedOff,blockedOn)};
      if (shaftComparison.visibleDelta < .005 || shaftComparison.blockedDelta > .01) throw new Error(`Sun shaft visibility or occlusion failed: ${JSON.stringify(shaftComparison)}`);
    }
    let motionSamples;
    if (args.includes('--samples')) {
      const first = await capture('motion', 0, join(out, 'motion-start.png'), 'final', true);
      const later = await capture('motion', duration/2, join(out, 'motion-middle.png'), 'final', true);
      const delta = diff(first,later); if (delta < .01) throw new Error('Motion samples appear identical');
      motionSamples = { delta, start:strip(first), middle:strip(later) };
    }
    const report = { ok: true, scene: sceneName, offline: true, width, height, timing, deltas, bloomComparison, shaftComparison, motionSamples, passes: comparisons.map(strip) };
    await writeFile(join(out, 'report.json'), JSON.stringify(report, null, 2), { flag: 'wx' }); completed = true;
    console.log(JSON.stringify({ ok: true, output: out, scene: sceneName, deltas }));
    process.exitCode = 0;
  } else {
  const frames = [], sampled = new Set(Array.from({ length: Math.min(6, count) }, (_, i) => Math.round(i * (count - 1) / (Math.min(6, count) - 1 || 1))));
  let previous = null, frozenRun = 0, longestFrozenRun = 0;
  for (let frame = 0; frame < count; frame++) {
    const file = join(temp, `frame-${String(frame).padStart(6, '0')}.png`);
    const result = await capture('motion', frame / fps, file);
    if (previous && diff(previous, result) < .01) frozenRun++; else frozenRun = 0;
    longestFrozenRun = Math.max(longestFrozenRun, frozenRun); previous = result;
    if (sampled.has(frame)) { await copyFile(file, join(out, `sample-${String(frame).padStart(6, '0')}.png`)); frames.push({ frame, t: frame / fps, ...result }); }
    if (args.includes('--sequence')) await copyFile(file, join(out, `frame-${String(frame).padStart(6, '0')}.png`));
  }
  const deltas = frames.slice(1).map((f, i) => diff(frames[i], f));
  const frozen = deltas.every(n => n < .1);
  if (args.includes('--expect-motion') && frozen) throw new Error('Expected motion but sampled frames are visually frozen');
  if (args.includes('--expect-motion') && longestFrozenRun >= fps) throw new Error(`Expected motion but ${longestFrozenRun + 1} consecutive frames appear frozen`);
  if (errors.length || blocked.length) throw new Error(`Browser errors: ${errors.join('; ')}; blocked external requests: ${blocked.join(', ')}`);
  const video = join(out, 'cinematic.mp4');
  await command(process.env.FFMPEG_PATH || 'ffmpeg', ['-hide_banner','-loglevel','error','-nostdin','-n','-framerate',String(fps),'-i',join(temp,'frame-%06d.png'),'-vf','zscale=transferin=iec61966-2-1:primariesin=709:matrixin=gbr:rangein=full:transfer=709:primaries=709:matrix=709:range=limited,format=yuv420p','-c:v','libx264','-preset','medium','-crf','18','-color_primaries','bt709','-color_trc','bt709','-colorspace','bt709','-color_range','tv','-movflags','+faststart',video], remaining());
  const probe = JSON.parse(await command(process.env.FFPROBE_PATH || 'ffprobe', ['-v','error','-count_frames','-select_streams','v:0','-show_entries','stream=codec_name,width,height,r_frame_rate,avg_frame_rate,nb_read_frames,duration,pix_fmt,color_space,color_transfer,color_primaries,color_range','-of','json',video], remaining()));
  const s = probe.streams?.[0], rate = value => { const [a,b] = String(value).split('/').map(Number); return a/b; };
  if (!s || s.codec_name !== 'h264' || s.width !== width || s.height !== height || s.pix_fmt !== 'yuv420p' || Number(s.nb_read_frames) !== count || Math.abs(rate(s.avg_frame_rate)-fps) > 1e-6 || Math.abs(rate(s.r_frame_rate)-fps) > 1e-6 || Math.abs(Number(s.duration)-duration) > 1/fps || s.color_space !== 'bt709' || s.color_transfer !== 'bt709' || s.color_primaries !== 'bt709' || s.color_range !== 'tv') throw new Error(`Encoded stream does not match contract: ${JSON.stringify(s)}`);
  const strip = ({ lum, ...rest }) => rest;
  const report = { ok: true, offline: true, timing, width, height, frameCount: count, expectedMotion: args.includes('--expect-motion'), frozen, longestFrozenRun, sampledMeanPixelDeltas: deltas, wide: strip(wide), detail: strip(detail), samples: frames.map(strip), video: s, warnings: frozen ? ['Sampled motion is static; pass --expect-motion when motion is required.'] : [] };
  await writeFile(join(out, 'report.json'), JSON.stringify(report, null, 2), { flag: 'wx' }); completed = true; console.log(JSON.stringify({ ok: true, output: out, video, timing, frameCount: count, frozen, sampledMeanPixelDeltas: deltas }));
  }
} finally {
  if (browser) await browser.close();
  if (server.listening) await new Promise(done => server.close(done));
  if (temp) await rm(temp, { recursive: true, force: true });
  if (created && !completed) await rm(out, { recursive: true, force: true });
}
