// Shared helpers for the demo scripts: production base URL, sign-in, recorded contexts with a
// visible cursor, and paced actions so every step is readable on video.
const path = require('path');
const fs = require('fs');
const { chromium, devices } = require(path.join(__dirname, '../../node_modules/playwright'));

const BASE = process.env.DEMO_BASE || 'https://eps-prototype.vercel.app';
const ROOT = path.join(__dirname, '../..');
const RAW = path.join(ROOT, 'demo-out/raw');
const STATE = path.join(ROOT, 'demo-out/state.json');
fs.mkdirSync(RAW, { recursive: true });

const IDS = {
  galaxia: '3dc5d5b1-2453-5e15-886e-b4b6eedcc859',
  promenada: 'd117b28d-9d6c-5ca0-ad7a-2f7d99ad39f8',
  promenadaSale: 'bac3a007-91b5-406c-bdad-0fc546c03fe4',
  festivalsBrand: '10e13cfb-71a6-5c5b-bf85-920697e8b3ae',
};
const SAMPLE = { brand: 'sample-nights', event: 'sample-night-dec-2026', shop: 'partner', code: 'PARTNERVIP' };

const log = (...a) => console.log(new Date().toISOString().slice(11, 19), ...a);
const state = () => (fs.existsSync(STATE) ? JSON.parse(fs.readFileSync(STATE, 'utf8')) : {});
const saveState = (s) => fs.writeFileSync(STATE, JSON.stringify({ ...state(), ...s }, null, 2));

// A round dot that follows the pointer (headless video has none), plus a ripple on click.
const CURSOR = `(() => {
  const add = () => {
    if (document.getElementById('__demo_cursor')) return;
    const d = document.createElement('div'); d.id = '__demo_cursor';
    d.style.cssText = 'position:fixed;left:-50px;top:-50px;display:none;width:22px;height:22px;margin:-11px 0 0 -11px;border-radius:50%;background:rgba(255,64,64,.55);border:2px solid #fff;box-shadow:0 0 0 1px rgba(0,0,0,.4);z-index:2147483647;pointer-events:none;transition:transform .12s';
    document.documentElement.appendChild(d);
    const mv = (e) => { d.style.display = 'block'; d.style.left = e.clientX + 'px'; d.style.top = e.clientY + 'px'; };
    addEventListener('mousemove', mv, true); addEventListener('pointermove', mv, true);
    addEventListener('mousedown', () => (d.style.transform = 'scale(.7)'), true);
    addEventListener('mouseup', () => (d.style.transform = 'scale(1)'), true);
  };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', add); else add();
})();`;

let browser;
async function launch(opts = {}) {
  browser = await chromium.launch({ slowMo: opts.slowMo ?? 60 });
  return browser;
}

/** A context: kind 'desktop' (1920×1080) or 'phone' (iPhone 13), optionally recorded. */
async function ctx(kind, locale, rec, storageState) {
  const base = kind === 'phone' ? { ...devices['iPhone 13'] } : { viewport: { width: 1280, height: 720 }, deviceScaleFactor: 1 };
  delete base.defaultBrowserType;
  const size = kind === 'phone' ? { width: 390, height: 664 } : { width: 1280, height: 720 };
  const c = await browser.newContext({ ...base, ...(storageState ? { storageState } : {}), ...(rec ? { recordVideo: { dir: path.join(RAW, rec), size } } : {}) });
  await c.addCookies([{ name: 'NEXT_LOCALE', value: locale, url: BASE }]);
  await c.addInitScript(CURSOR);
  const p = await c.newPage();
  p.errors = [];
  p.on('console', (m) => { if (m.type() === 'error') p.errors.push(m.text().slice(0, 200)); });
  p.on('pageerror', (e) => p.errors.push('PAGEERROR ' + String(e).slice(0, 200)));
  p.cursor = { x: 200, y: 200 };
  p.t0 = Date.now();
  await p.mouse.move(kind === 'phone' ? 195 : 640, kind === 'phone' ? 420 : 400);
  p.marks = {};
  return p;
}

const pause = (p, ms) => p.waitForTimeout(ms);
/** Note the video time (seconds) of a moment, for trimming. */
const mark = (p, name) => { p.marks[name] = (Date.now() - p.t0) / 1000; };

/** Glide the cursor to the element, pause, then click it. */
async function tap(p, loc, o = {}) {
  await loc.scrollIntoViewIfNeeded().catch(() => {});
  const b = await loc.boundingBox();
  if (b) {
    const x = b.x + b.width / 2, y = b.y + b.height / 2;
    await p.mouse.move(x, y, { steps: 18 });
    p.cursor = { x, y };
  }
  await pause(p, o.before ?? 350);
  await loc.click(o.click);
  await pause(p, o.after ?? 600);
}

/** Click a field and type into it at a readable pace. */
async function type(p, loc, text, o = {}) {
  await tap(p, loc, { after: 150 });
  await loc.fill('');
  await loc.pressSequentially(text, { delay: o.delay ?? 45 });
  await pause(p, o.after ?? 500);
}

/** Smoothly scroll the page so the element is in view. */
async function show(p, loc, o = {}) {
  await loc.evaluate((el, block) => el.scrollIntoView({ behavior: 'smooth', block }), o.block ?? 'center').catch(() => {});
  await pause(p, o.after ?? 900);
}

async function signInOrganiser(p) {
  await p.goto(BASE + '/sign-in');
  await p.getByTestId('demo-organiser').click();
  await p.waitForURL(/\/studio/, { timeout: 60000 });
}
async function signInFan(p) {
  await p.goto(BASE + '/sign-in');
  await p.getByTestId('demo-fan').click();
  await p.waitForURL(/\/status$/, { timeout: 60000 });
}

/** Close a context and return the recorded file renamed to name.webm in RAW. */
async function finish(p, name) {
  const v = p.video();
  await p.context().close();
  if (!v) return null;
  const src = await v.path();
  const dst = path.join(RAW, name + '.webm');
  fs.renameSync(src, dst);
  fs.writeFileSync(path.join(RAW, name + '.json'), JSON.stringify({ ...p.marks, t0: p.t0 / 1000 }));
  if (p.errors.length) log('console errors in', name, p.errors);
  return dst;
}

module.exports = { BASE, ROOT, RAW, IDS, SAMPLE, log, state, saveState, launch, ctx, pause, mark, tap, type, show, signInOrganiser, signInFan, finish, devices };
