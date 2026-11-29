const assert = require('node:assert/strict');
const { execFileSync, spawn } = require('node:child_process');
const { mkdtemp, readFile, realpath, rm, writeFile } = require('node:fs/promises');
const { createServer } = require('node:net');
const path = require('node:path');
const { _electron } = require('../../web/node_modules/playwright');

const binary = path.resolve(process.argv[2] ?? 'release/mac-arm64/Bonfire.app/Contents/MacOS/Bonfire');
const firelink = path.resolve('.cache/test/firelink');
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

async function until(check, message) {
  for (let i = 0; i < 120; i++) {
    const result = await check();
    if (result) return result;
    await pause(100);
  }
  throw new Error(message);
}

async function startHub(root, name, children) {
  const probe = createServer();
  await new Promise((resolve) => probe.listen(0, '127.0.0.1', resolve));
  const listen = `127.0.0.1:${probe.address().port}`;
  await new Promise((resolve) => probe.close(resolve));
  const origin = `https://${listen}`;
  const config = path.join(root, `${name}.toml`);
  await writeFile(config, `name = "${name}"
listen = "${listen}"
url = "${origin}"
data_dir = "${path.join(root, name)}"
[tls]
mode = "self"
[update]
check = false
`);
  const env = { ...process.env, BONFIRE_HOME: path.join(root, 'unused-bonfire-home'), FIRELINK_LOG: 'debug' };
  const proc = spawn(firelink, ['serve', '-config', config], { env, stdio: ['ignore', 'ignore', 'pipe'] });
  let log = '';
  proc.stderr.on('data', (chunk) => { log += chunk; });
  const closed = new Promise((resolve) => proc.once('close', resolve));
  children.push(async () => { proc.kill('SIGTERM'); await closed; });
  await until(() => /listening|serving hub/.test(log) || (() => {
    try {
      execFileSync('curl', ['--insecure', '--silent', '--max-time', '0.3', origin], { stdio: 'ignore' });
      return true;
    } catch { return false; }
  })(), `fixture hub ${name} failed to start`);
  const output = execFileSync(firelink, ['kindle', '-config', config, 'device', 'desktop-smoke'], { encoding: 'utf8', env });
  const invite = new URL(output.match(/bonfire:\/\/kindle\?[^\s]+/u)[0]);
  return {
    pair: { address: invite.searchParams.get('hub'), code: invite.searchParams.get('code'), pin: invite.searchParams.get('pin') },
    connections: () => (log.match(/client connected[^\n]*platform=desktop/g) ?? []).length,
    drops: () => (log.match(/msg="link closed"[^\n]*\bkind=client\b/g) ?? []).length,
  };
}

async function persona(window, color) {
  return window.evaluate(async (color) => {
    if (color) {
      const canvas = document.createElement('canvas');
      canvas.width = 2;
      canvas.height = 2;
      const ctx = canvas.getContext('2d');
      ctx.fillStyle = color;
      ctx.fillRect(0, 0, 2, 2);
      const body = await new Promise((resolve) => canvas.toBlob(resolve, 'image/png'));
      const put = await fetch('/v1/personas/fire_keeper', { method: 'PUT', body });
      if (!put.ok) throw new Error(`persona PUT: ${put.status}`);
    }
    const get = await fetch('/v1/personas/fire_keeper');
    if (!get.ok) throw new Error(`persona GET: ${get.status}`);
    return get.headers.get('ETag');
  }, color);
}

async function smoke() {
  const root = await realpath(await mkdtemp('/tmp/bonfire-desktop-smoke-'));
  const profile = path.join(root, 'profile');
  const children = [];
  let instance;
  const open = async () => {
    instance = await _electron.launch({ executablePath: binary, args: [`--user-data-dir=${profile}`, '--use-mock-keychain'] });
    assert.equal(await instance.evaluate(({ app }) => app.getPath('userData')), profile);
    return instance.firstWindow();
  };
  const pair = async (window, { address, code, pin }) => {
    await window.getByLabel('Firelink 地址').fill(address);
    await window.getByLabel('设备配对码').fill(code);
    await window.getByLabel('证书指纹（自签证书必填）').fill(pin);
    const next = instance.waitForEvent('window');
    await window.getByRole('button', { name: '配对', exact: true }).click();
    return next;
  };
  const bootstrap = (window) => window.evaluate(() => window.bonfireDesktop.bootstrap());
  try {
    const alpha = await startHub(root, 'desktop-alpha', children);
    const beta = await startHub(root, 'desktop-beta', children);
    const empty = await open();
    await empty.getByRole('heading', { name: '连接 Firelink' }).waitFor();
    const shell = await instance.browserWindow(empty);
    await shell.evaluate((win) => win.setSize(480, 640));
    for (const theme of ['dark', 'light']) {
      await empty.emulateMedia({ colorScheme: theme });
      await empty.waitForFunction((theme) => document.documentElement.dataset.theme === theme, theme);
      assert.ok(await empty.getByRole('button', { name: '配对', exact: true }).isVisible());
    }
    assert.deepEqual(await empty.evaluate(() => [typeof require, typeof process, window.open('https://example.invalid')]),
      ['undefined', 'undefined', null]);
    assert.equal(await empty.evaluate(() => fetch('/v1/pair').then((r) => r.status)), 404);
    console.log('Packaged app opened offline with only the restricted bridge');

    const a = await pair(empty, alpha.pair);
    await a.getByRole('combobox', { name: 'Firelink 空间' }).waitFor();
    const stateA = await bootstrap(a);
    assert.equal(stateA.current.label, 'desktop-alpha');
    await until(alpha.connections, 'first hub did not receive the desktop Hello');
    const tagA = await persona(a, '#bf3400');
    console.log('First hub paired over pinned HTTPS and received desktop Hello over WSS');

    await a.getByRole('button', { name: '添加 Firelink' }).click();
    const b = await pair(a, beta.pair);
    await b.getByRole('combobox', { name: 'Firelink 空间' }).waitFor();
    const stateB = await bootstrap(b);
    assert.equal(stateB.active, stateB.current.id);
    assert.equal(stateB.current.label, 'desktop-beta');
    assert.deepEqual(stateB.spaces.map((space) => space.label), ['desktop-alpha', 'desktop-beta']);
    await until(beta.connections, 'second hub did not receive the desktop Hello');
    const tagB = await persona(b, '#0010bf');
    assert.notEqual(tagA, tagB);
    assert.equal(await persona(a), tagA);
    const aSession = await instance.browserWindow(a);
    const bSession = await instance.browserWindow(b);
    const ids = await Promise.all([aSession, bSession].map((item) => item.evaluate((win) => win.id)));
    assert.equal(await instance.evaluate(({ BrowserWindow }, [aId, bId]) =>
      BrowserWindow.fromId(aId).webContents.session === BrowserWindow.fromId(bId).webContents.session, ids), false);
    await b.getByRole('combobox', { name: 'Firelink 空间' }).selectOption(stateA.current.id);
    await until(async () => (await bootstrap(a)).active === stateA.current.id, 'active space did not switch');
    assert.equal(await persona(a), tagA);
    console.log('Both hubs stay separate, including identical authenticated avatar URLs');

    await instance.evaluate(({ powerMonitor }) => powerMonitor.emit('lock-screen'));
    await until(() => alpha.drops() && beta.drops(), 'locking did not disconnect both test hubs');
    assert.equal((await bootstrap(a)).focused, false);
    await instance.evaluate(({ powerMonitor }) => powerMonitor.emit('unlock-screen'));
    await until(() => alpha.connections() > 1, 'active space did not reconnect after unlocking');
    const url = `bonfire://warp/${stateB.current.id}/test-machine/test-env/test-session`;
    await instance.evaluate(({ app }, url) => app.emit('open-url', { preventDefault() {} }, url), url);
    await until(async () => (await bootstrap(b)).active === stateB.current.id, 'warp did not activate its hub');
    assert.equal((await bootstrap(b)).route, 'test-machine/test-env/test-session');
    await b.getByRole('combobox', { name: 'Firelink 空间' }).selectOption(stateA.current.id);
    await until(async () => (await bootstrap(a)).active === stateA.current.id, 'active space did not switch back');
    console.log('Screen lock parked both hub connections, and a warp link selected its own space');

    const beforeHide = alpha.drops();
    await aSession.evaluate((win) => win.close());
    await until(() => alpha.drops() > beforeHide, 'closing the window did not park the active connection');
    assert.equal(await aSession.evaluate((win) => win.isVisible()), false);
    const beforeOpen = alpha.connections();
    await instance.evaluate(({ app }) => app.emit('activate'));
    await until(() => alpha.connections() > beforeOpen, 'activating Bonfire did not reconnect the space');
    console.log('Closing the window parked Bonfire in the tray, and reopening restored the active connection');

    await instance.close();
    instance = undefined;
    const saved = JSON.parse(await readFile(path.join(profile, 'spaces.json'), 'utf8'));
    assert.equal(saved.active, stateA.current.id);
    assert.equal(saved.spaces.length, 2);
    assert.ok(saved.spaces.every((space) => space.sealed && !Object.hasOwn(space, 'token')));
    const restarted = await open();
    await restarted.getByRole('combobox', { name: 'Firelink 空间' }).waitFor();
    assert.equal((await bootstrap(restarted)).current.id, stateA.current.id);
    assert.equal(await persona(restarted), tagA);
    console.log('Encrypted credentials and the active space survived restart');
  } finally {
    try { await instance?.close(); } finally {
      await Promise.all(children.map((stop) => stop()));
      await rm(root, { recursive: true, force: true });
    }
  }
}

smoke().catch((error) => { console.error(error); process.exitCode = 1; });
