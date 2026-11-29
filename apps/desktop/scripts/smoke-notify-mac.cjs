const assert = require('node:assert/strict');
const { spawn } = require('node:child_process');
const { mkdtemp, realpath, rm } = require('node:fs/promises');
const path = require('node:path');
const readline = require('node:readline');
const { _electron } = require('../../web/node_modules/playwright');

const binary = path.resolve(process.argv[2] ?? 'release/mac-arm64/Bonfire.app/Contents/MacOS/Bonfire');
const fixture = path.resolve(process.argv[3] ?? '.cache/test/notify-hub');

async function until(check, message) {
  for (let i = 0; i < 100; i++) {
    const result = await check();
    if (result) return result;
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  throw new Error(message);
}

async function smoke() {
  const root = await realpath(await mkdtemp('/tmp/bonfire-notify-smoke-'));
  const env = { ...process.env, BONFIRE_HOME: path.join(root, 'unused-daemon'), BONFIRE_DESKTOP_NOTIFY_SMOKE: '1' };
  const hub = spawn(fixture, ['-test.run=^TestDesktopNotificationSmokeHub$', '-test.timeout=90s'], { env });
  hub.stderr.pipe(process.stderr);
  const exited = new Promise((resolve, reject) => {
    hub.once('close', resolve);
    hub.once('error', reject);
  });
  const lines = readline.createInterface({ input: hub.stdout })[Symbol.asyncIterator]();
  const read = async () => {
    const { value, done } = await lines.next();
    assert.ok(!done && value.startsWith('{'), 'fixture returned no JSON response');
    return JSON.parse(value);
  };
  const send = (command) => { hub.stdin.write(command + '\n'); return read(); };
  let instance;
  try {
    const pair = await read();
    instance = await _electron.launch({ executablePath: binary, env, args: [
      `--user-data-dir=${path.join(root, 'profile')}`, '--use-mock-keychain',
    ] });
    await instance.evaluate(({ Notification, Tray }) => {
      const capture = globalThis.bonfireNotificationSmoke = { failures: [], calls: [] };
      const setContextMenu = Tray.prototype.setContextMenu;
      Tray.prototype.setContextMenu = function (menu) {
        capture.menu = menu;
        return setContextMenu.call(this, menu);
      };
      const show = Notification.prototype.show;
      Notification.prototype.show = function () {
        capture.calls.push({ title: this.title, body: this.body, actions: this.actions.length, hasReply: this.hasReply });
        capture.notice = this;
        this.on('failed', (_event, error) => capture.failures.push(String(error)));
        return show.call(this);
      };
    });
    const empty = await instance.firstWindow();
    await empty.getByLabel('Firelink 地址').fill(pair.address);
    await empty.getByLabel('设备配对码').fill(pair.code);
    await empty.getByLabel('证书指纹（自签证书必填）').fill(pair.pin);
    const paired = instance.waitForEvent('window');
    await empty.getByRole('button', { name: '配对', exact: true }).click();
    const page = await paired;
    const state = await page.evaluate(() => window.bonfireDesktop.bootstrap());
    const optIn = 'desktop-notify:' + state.current.id;
    await until(() => instance.evaluate((_, id) => {
      const item = globalThis.bonfireNotificationSmoke.menu?.getMenuItemById(id);
      if (!item) return false;
      if (item.checked) throw new Error('desktop notifications must start off');
      item.click({});
      return true;
    }, optIn), 'negotiated desktop opt-in absent from tray');
    assert.deepEqual(await send('ready'), { ready: false }, 'the foreground window should use its badge');
    const win = await instance.browserWindow(page);
    await win.evaluate((window) => window.blur());
    await until(async () => (await send('ready')).ready, 'unfocused desktop did not become eligible');
    assert.deepEqual(await send('question'), { opened: true });
    await until(() => instance.evaluate(async ({ Notification }) => {
      const capture = globalThis.bonfireNotificationSmoke;
      if (capture.failures.length) throw new Error('OS notification failed: ' + capture.failures.join(', '));
      return (await Notification.getHistory()).some(({ title }) => title === 'notification-smoke · Fixture session');
    }), 'notification did not appear in macOS Notification Center');
    const calls = await instance.evaluate(() => globalThis.bonfireNotificationSmoke.calls);
    assert.deepEqual(calls, [{ title: 'notification-smoke · Fixture session', body: 'Pick a color', actions: 0, hasReply: false }]);
    assert.deepEqual(await send('phone'), { phone: 0 });
    const trayShows = (label) => instance.evaluate((_, text) =>
      globalThis.bonfireNotificationSmoke.menu?.items.some((item) => item.label === text), label);
    await until(() => trayShows('notification-smoke · 已连接 · 1 件要你回答'), 'missing live space count');
    await instance.evaluate(({ powerMonitor }) => powerMonitor.emit('lock-screen'));
    await until(() => trayShows('notification-smoke · 未连接 · 上次 1 件要你回答'), 'missing last known count while parked');
    await instance.evaluate(({ powerMonitor }) => powerMonitor.emit('unlock-screen'));
    await until(async () => (await send('ready')).ready, 'desktop did not report ready after unlock');
    await until(() => trayShows('notification-smoke · 已连接 · 1 件要你回答'), 'missing space count after unlock');
    assert.equal(await instance.evaluate(() => globalThis.bonfireNotificationSmoke.calls.length), 1);
    assert.deepEqual(await send('phone'), { phone: 0 });
    await instance.evaluate(() => globalThis.bonfireNotificationSmoke.notice.emit('click'));
    await page.waitForFunction((key) => window.bonfireDesktop.bootstrap().then((state) => state.route === key), pair.session);
    await page.getByText('Pick a color', { exact: true }).first().waitFor();
    console.log('macOS Notification Center received one native question notification, click opened its session, and the fake phone sender recorded zero pushes');
  } finally {
    try {
      if (instance) {
        await instance.evaluate(() => globalThis.bonfireNotificationSmoke?.notice?.close()).catch(() => {});
        await instance.close();
      }
    } finally {
      hub.stdin.end();
      try { assert.equal(await exited, 0, 'fixture Firelink failed'); }
      finally { await rm(root, { recursive: true, force: true }); }
    }
  }
}

smoke().catch((error) => { console.error(error); process.exitCode = 1; });
