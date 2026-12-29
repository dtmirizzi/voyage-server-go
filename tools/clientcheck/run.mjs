// Drives the real Voyage web client (the canvas login scene + the game) in a
// headless browser, all the way from a brand-new account to a character standing
// in the world, then reports whether that character can act (attack / jump).
//
// It is deliberately end-to-end and UI-driven: the point is to exercise the same
// path a player takes, so a bug in the server shows up the way a player sees it.
//
//   cd tools/clientcheck && npm install
//   node run.mjs                      # defaults: http://localhost:3000, goserver
//   SERVER=gameserver node run.mjs     # against the Java server
//   HEADED=1 node run.mjs              # watch it run
//
// The client's canvas layout is fixed for a 1100x700 viewport, so the scene
// coordinates below are stable. Every step is screenshotted into OUT (default
// /tmp/clientcheck) so a failure can be looked at rather than guessed at.

import fs from 'node:fs';
import path from 'node:path';
import { chromium } from 'playwright-core';

// ------------------------------------------------------------------ config
const CFG = {
  url: process.env.CLIENT_URL || 'http://localhost:3000',
  server: process.env.SERVER || 'goserver',
  user: process.env.ACCOUNT || `pw${Date.now() % 100000}`,
  password: process.env.PASSWORD || 'QualTest123!',
  charName: process.env.CHAR_NAME || `PwHero${Date.now() % 10000}`.slice(0, 12),
  accountSlotsFull: process.env.REUSE_EXISTING === '1', // skip creation, use an existing character
  out: process.env.OUT || '/tmp/clientcheck',
  headed: process.env.HEADED === '1',
  timeoutMs: Number(process.env.STEP_TIMEOUT_MS || 30000),
};
const VIEW = { width: 1100, height: 700 };

// Scene coordinates (CSS px), fixed for the viewport above.
const AT = {
  serverText: [300, 555],
  logIn: [830, 285],
  tosOk: [652, 505],
  genderOk: [720, 408],
  worldBoard: [370, 220],
  channel1: [370, 343],
  enterChannel: [729, 531],
  newCharacter: [817, 232],
  startCharacter: [817, 190],
  selectType: [740, 486],
  nameOk: [725, 340],
  appearanceOk: [735, 521],
  tutorialOk: [785, 468],   // the Maple Island 'Basic Actions' popup's OK (blocks input until closed)
};

fs.mkdirSync(CFG.out, { recursive: true });
let step = 0;
const shots = [];
const log = (...a) => console.log(...a);

function where(stepName) {
  step += 1;
  return path.join(CFG.out, `${String(step).padStart(2, '0')}-${stepName}.png`);
}
async function shot(page, stepName) {
  const p = where(stepName);
  await page.screenshot({ path: p });
  shots.push(p);
  log(`     · screenshot ${path.basename(p)}`);
  return p;
}

// ------------------------------------------------------------------ browser
function findChrome() {
  if (process.env.CHROME_PATH) return process.env.CHROME_PATH;
  // the ms-playwright cache (macOS and Linux layouts)
  const cacheRoots = [
    path.join(process.env.HOME || '', 'Library/Caches/ms-playwright'), // macOS
    path.join(process.env.HOME || '', '.cache/ms-playwright'),          // Linux
  ];
  for (const root of cacheRoots) {
    if (!fs.existsSync(root)) continue;
    const versions = fs.readdirSync(root).filter((d) => d.startsWith('chromium-')).sort();
    for (const v of versions.reverse()) {
      const base = path.join(root, v);
      const inner = fs.readdirSync(base).find((n) => n.startsWith('chrome-'));
      if (!inner) continue;
      const p = path.join(base, inner);
      const apps = fs.existsSync(p) ? fs.readdirSync(p).filter((n) => n.endsWith('.app')) : [];
      for (const app of apps) {
        const mac = path.join(p, app, 'Contents/MacOS');
        if (fs.existsSync(mac)) {
          const exe = fs.readdirSync(mac).find((n) => !n.includes('crashpad') && !n.includes('Helper'));
          if (exe) return path.join(mac, exe);
        }
      }
      const linux = path.join(p, 'chrome-linux', 'chrome');
      if (fs.existsSync(linux)) return linux;
    }
  }
  // a system Chrome / Chromium
  const sys = [
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    '/Applications/Chromium.app/Contents/MacOS/Chromium',
    '/usr/bin/google-chrome',
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
  ];
  for (const s of sys) if (fs.existsSync(s)) return s;
  throw new Error('no Chromium found: set CHROME_PATH, or `npx playwright install chromium`');
}

// ------------------------------------------------------------------ helpers
async function waitForInputs(page, n, what, timeout = CFG.timeoutMs) {
  const start = Date.now();
  for (;;) {
    const count = await page.evaluate(() => document.querySelectorAll('input').length);
    if (count === n) return;
    if (Date.now() - start > timeout) {
      throw new Error(`timed out waiting for ${what}: saw ${count} input(s), wanted ${n}`);
    }
    await page.waitForTimeout(200);
  }
}
async function click(page, [x, y], what) {
  log(`     · click ${what} at (${x}, ${y})`);
  await page.mouse.click(x, y);
}
const wait = (page, ms) => page.waitForTimeout(ms);

// ------------------------------------------------------------------ the flow
async function run() {
  const exe = findChrome();
  log(`client-check: ${CFG.url} via ${CFG.server}`);
  log(`  chromium: ${exe}`);

  const browser = await chromium.launch({ executablePath: exe, headless: !CFG.headed });
  const page = await browser.newPage({ viewport: VIEW });
  const problems = [];
  page.on('pageerror', (e) => problems.push('pageerror: ' + String(e).slice(0, 300)));
  page.on('console', (m) => { if (m.type() === 'error' && !m.text().includes('404')) problems.push('console: ' + m.text().slice(0, 200)); });

  try {
    // The client keeps its server choice in localStorage; set it up front so the
    // run does not depend on clicking the title screen's server label.
    await page.addInitScript((server) => {
      try {
        localStorage.setItem('maple.server', server);
        localStorage.setItem('maple.saveid', '0');   // don't pre-fill the ID field
        localStorage.removeItem('maple.user');
      } catch { /* ignore */ }
    }, CFG.server);

    log('  [1] login');
    await page.goto(CFG.url + '/?debug', { waitUntil: 'load', timeout: CFG.timeoutMs });
    await waitForInputs(page, 2, 'the login fields');
    const ins = await page.$$('input');
    await ins[0].click();
    await ins[0].fill(CFG.user);
    await ins[1].click();
    await ins[1].fill(CFG.password);
    await shot(page, 'login-filled');
    await click(page, AT.logIn, 'Log in');
    await wait(page, 3500);

    // A brand-new account gets the Terms of Service, then the gender prompt.
    // Both are canvas dialogs: scroll the TOS to its end, then OK.
    log('  [2] terms of service (new account)');
    await page.mouse.move(500, 350);
    for (let i = 0; i < 60; i++) { await page.mouse.wheel(0, 400); await page.waitForTimeout(25); }
    await wait(page, 400);
    await click(page, AT.tosOk, 'OK');
    await wait(page, 2500);
    await shot(page, 'after-tos');

    log('  [3] gender');
    await click(page, AT.genderOk, 'OK');
    await wait(page, 3000);
    await shot(page, 'after-gender');

    log('  [4] world and channel');
    await click(page, AT.worldBoard, 'Scania');
    await wait(page, 2000);
    await click(page, AT.channel1, 'CH.1');
    await wait(page, 1000);
    await click(page, AT.enterChannel, 'Enter Channel');
    await wait(page, 3500);
    await shot(page, 'character-select');

    log('  [5] create a character');
    await click(page, AT.newCharacter, 'Create a character');
    await wait(page, 2500);
    await click(page, AT.selectType, 'Select (Explorer)');
    await wait(page, 2500);
    await waitForInputs(page, 1, 'the character name field');
    const nameIn = (await page.$$('input'))[0];
    await nameIn.click();
    await nameIn.fill(CFG.charName);
    await shot(page, 'name-filled');
    await click(page, AT.nameOk, 'name OK');
    await wait(page, 2500);
    await shot(page, 'appearance');
    await click(page, AT.appearanceOk, 'appearance OK');
    await wait(page, 3000);
    await shot(page, 'character-made');

    log('  [6] enter the world');
    // the new character stands on the bridge; select it, then Start
    await click(page, [420, 390], 'the character on the bridge');
    await wait(page, 1200);
    await click(page, AT.startCharacter, 'Start');
    // wait for the game object the client exposes (?debug -> globalThis.maple)
    let state = null;
    for (let i = 0; i < 60; i++) {
      state = await page.evaluate(() => {
        const g = globalThis.maple || globalThis.game;
        if (!g || !g.map) return null;
        return {
          uiLocked: !!g.uiLocked,
          uiDisabled: !!g.uiDisabled,
          mapId: g.map?.id ?? null,
          fieldLimit: g.map?.info?.fieldLimit ?? null,
          hp: g.stats?.hp ?? null,
          job: g.stats?.job ?? null,
          level: g.stats?.level ?? null,
          canJump: typeof g.jumpAllowed === 'function' ? g.jumpAllowed() : null,
        };
      }).catch(() => null);
      if (state) break;
      await wait(page, 500);
    }
    await shot(page, 'in-world');

    if (!state) {
      log('');
      log('  result');
      log('    ✗ never reached the world (no game object)');
      report(false, null, problems);
      return;
    }

    // [7] actually press the bound keys and watch the character. Alt = jump
    // (DEFAULT_KEY 0x56 / DA 53) and Ctrl = attack (0x29 / DA 52), per
    // Voyage-Client src/input/keymap.js.
    // The Maple Island tutorial pops a 'Basic Actions' panel that takes focus and
    // swallows the keys until it is closed. This is the client's own window, shown
    // on both the Java and Go servers, so close it (its OK) before pressing keys.
    log('  [7] close the Basic Actions tutorial popup');
    await click(page, AT.tutorialOk, 'tutorial OK');
    await wait(page, 1200);
    await shot(page, 'after-tutorial-ok');

    // The client ignores keys whose event target is an <input> (and any that arrive
    // while a .modal-overlay is up), so move focus off the text fields and onto the
    // canvas first.
    log('  [8] focus the game canvas');
    const focusState = await page.evaluate(() => {
      document.activeElement?.blur?.();
      return { active: document.activeElement?.tagName || null, overlay: !!document.querySelector('.modal-overlay') };
    });
    log(`     · activeElement=${focusState.active} modalOverlay=${focusState.overlay}`);
    await page.bringToFront();
    await click(page, [550, 250], 'an empty part of the map');   // focus the canvas
    await wait(page, 800);

    log('  [9] press jump (Alt) and attack (Ctrl)');
    const readPlayer = () => page.evaluate(() => {
      const g = globalThis.maple || globalThis.game;
      if (!g || !g.player) return null;
      return { y: Math.round(g.player.y), vy: Math.round(g.player.vy || 0), attack: !!g.player.attack, stance: g.player.stance ?? null };
    });
    const snap = async () => {
      let best = await readPlayer();
      const start = Date.now();
      while (Date.now() - start < 1500) {
        const p = await readPlayer();
        if (p && (!best || p.y < best.y || p.attack)) best = p;
        if (p && p.attack) return p;
        await wait(page, 60);
      }
      return best;
    };

    await page.evaluate(() => { globalThis.__keys = []; addEventListener('keydown', (e) => globalThis.__keys.push({ code: e.code, key: e.key, target: e.target?.tagName })); });
    const before = await readPlayer();
    await page.keyboard.down('Alt'); await wait(page, 140); await page.keyboard.up('Alt');
    const jump = await snap();
    const jumped = !!(before && jump && (jump.y < before.y || jump.vy < 0));
    log(`    jump: y ${before?.y} -> ${jump?.y} (vy ${jump?.vy})  ${jumped ? '✓ jumped' : '✗ no jump'}`);

    await wait(page, 600);
    await page.keyboard.down('Control'); await wait(page, 160); await page.keyboard.up('Control');
    const atk = await snap();
    const attacked = !!(atk && atk.attack);
    log(`    attack: attack=${atk?.attack}  ${attacked ? '✓ attacked' : '✗ no attack'}`);

    const seenKeys = await page.evaluate(() => globalThis.__keys || []);
    log(`     · keydown events seen: ${JSON.stringify(seenKeys.slice(0, 4))}`);
    await shot(page, 'after-jump-attack');

    const canAct = !state.uiLocked && !state.uiDisabled && (state.hp ?? 0) > 0;
    const acted = jumped || attacked;
    log('');
    log('  result');
    log(`    map=${state.mapId} level=${state.level} job=${state.job} hp=${state.hp}`);
    log(`    uiLocked=${state.uiLocked} uiDisabled=${state.uiDisabled} fieldLimit=${state.fieldLimit} jumpAllowed=${state.canJump}`);
    log(`    ${jumped ? '✓' : '✗'} jump   ${attacked ? '✓' : '✗'} attack`);
    const ok = canAct && acted;
    log(`    ${ok ? '✓' : '✗'} character can act`);
    report(ok, { ...state, jumped, attacked }, problems);
  } catch (e) {
    log('  ✗ failed:', e.message);
    try { await shot(page, 'failure'); } catch { /* ignore */ }
    report(false, null, [...problems, e.message]);
  } finally {
    await browser.close();
  }
}

function report(ok, state, problems) {
  const out = { ok, config: { ...CFG, password: undefined }, state, problems, screenshots: shots };
  fs.writeFileSync(path.join(CFG.out, 'result.json'), JSON.stringify(out, null, 2));
  if (problems.length) { log('  page problems:'); for (const p of problems.slice(0, 8)) log('    -', p); }
  log(`  screenshots in ${CFG.out}`);
  process.exit(ok ? 0 : 1);
}

run();
