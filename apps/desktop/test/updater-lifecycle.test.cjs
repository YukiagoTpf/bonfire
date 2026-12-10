const assert = require('node:assert/strict');
const { createHash } = require('node:crypto');
const { EventEmitter } = require('node:events');
const { readFileSync } = require('node:fs');
const fs = require('node:fs/promises');
const { tmpdir } = require('node:os');
const path = require('node:path');
const test = require('node:test');
const { runInNewContext } = require('node:vm');
const { Updater } = require('../src/updater.cjs');

const windows = { name: 'desktop-windows-amd64', file: 'desktop-windows-amd64.exe' };
const mac = { name: 'desktop-darwin-arm64', file: 'desktop-darwin-arm64.zip' };
const bytes = Buffer.from('verified desktop package');
const minute = 60_000;

async function exists(file) {
  return fs.lstat(file).then(() => true, (error) => {
    if (error.code !== 'ENOENT') throw error;
    return false;
  });
}

function fakeClock() {
  let now = 1_000_000;
  const jobs = new Map();
  const add = (fn, ms, interval) => {
    const id = Symbol();
    jobs.set(id, { fn, at: now + ms, interval });
    return id;
  };
  return {
    now: () => now,
    timers: {
      setTimeout: (fn, ms) => add(fn, ms, 0),
      setInterval: (fn, ms) => add(fn, ms, ms),
      clearTimeout: (id) => jobs.delete(id),
      clearInterval: (id) => jobs.delete(id),
    },
    tick(ms) {
      const end = now + ms;
      for (const [id, job] of [...jobs].sort((a, b) => a[1].at - b[1].at)) {
        if (job.at > end || !jobs.has(id)) continue;
        now = job.at;
        if (job.interval) job.at += job.interval;
        else jobs.delete(id);
        job.fn();
      }
      now = end;
    },
  };
}

async function fixture(t, options = {}) {
  const home = await fs.mkdtemp(path.join(tmpdir(), 'bonfire-updater-'));
  t.after(() => fs.rm(home, { recursive: true, force: true }));
  const root = path.join(home, 'updates');
  const calls = [];
  const clock = fakeClock();
  const platform = options.platform ?? windows;
  let visible = true;
  const updater = new Updater({
    app: { isPackaged: true, getPath: () => home, quit: () => calls.push('quit') },
    root, platform, build: 22, space: () => undefined, token: () => assert.fail('unexpected network'),
    windowVisible: () => visible, changed() {}, ...clock,
    target: async () => 'installed-app',
    install: async (pending, target, { reopen, handoff }) => handoff(() => calls.push({ pending, target, reopen })),
    ...options,
  });
  t.after(() => updater.stop());
  return {
    updater, clock, home, root, calls, visible: (value) => { visible = value; },
    pendingFile: path.join(root, 'pending.json'), marker: path.join(root, 'start-hidden'),
    async packageAt(parent = root) {
      await fs.mkdir(parent, { recursive: true });
      const dir = await fs.mkdtemp(path.join(parent, 'download-'));
      const file = path.join(dir, platform.file);
      await fs.writeFile(file, bytes);
      const pending = { build: 23, version: '0.4.2', hash: createHash('sha256').update(bytes).digest('hex'),
        size: bytes.length, dir, file };
      if (platform === mac) {
        pending.bundle = path.join(dir, 'extract', 'Bonfire.app');
        await fs.mkdir(pending.bundle, { recursive: true });
      }
      return pending;
    },
  };
}

test('pending metadata survives stop and can install offline on the next startup', async (t) => {
  const f = await fixture(t);
  const pending = await f.packageAt();
  await f.updater.savePending(pending);
  assert.deepEqual(JSON.parse(await fs.readFile(f.pendingFile, 'utf8')), pending);
  if (process.platform !== 'win32') assert.equal((await fs.stat(f.pendingFile)).mode & 0o777, 0o600);
  assert.deepEqual((await fs.readdir(f.root)).sort(), [path.basename(pending.dir), 'pending.json']);
  f.updater.stop();
  const orphan = await f.packageAt();
  const log = path.join(f.root, 'install.log');
  await fs.writeFile(log, Buffer.alloc(256 * 1024));

  const next = new Updater({
    app: { isPackaged: true, quit: () => f.calls.push('quit') },
    root: f.root, platform: windows, build: 22, target: async () => 'installed-app', changed() {},
    space: () => assert.fail('startup must not need a space'),
    install: async (update, target, { reopen, handoff }) => handoff(() => f.calls.push({ pending: update, target, reopen })),
  });
  assert.equal(await next.applyAtStartup(), true);
  assert.deepEqual(f.calls, [{ pending, target: 'installed-app', reopen: true }, 'quit']);
  assert.equal(await exists(f.pendingFile), false);
  assert.equal(await exists(orphan.dir), false);
  assert.equal((await fs.stat(log)).size, 0);
});

test('startup discards invalid or unusable records and only removes downloads inside its root', async (t) => {
  const cases = {
    'current build': async (pending) => { pending.build = 22; },
    'old build': async (pending) => { pending.build = 21; },
    'hash mismatch': async (pending) => fs.writeFile(pending.file, Buffer.alloc(bytes.length)),
    'missing file': async (pending) => fs.unlink(pending.file),
    'outside directory': async (pending, f) => Object.assign(pending, await f.packageAt(f.home)),
    'outside file': async (pending, f) => { pending.file = (await f.packageAt(f.home)).file; },
    'symlinked directory': async (pending, f) => {
      const outside = await f.packageAt(f.home);
      await fs.rm(pending.dir, { recursive: true });
      await fs.symlink(outside.dir, pending.dir, 'junction');
    },
    'unusable installed path': async (_pending, f) => { f.updater.target = async () => null; },
    'installer failure': async (_pending, f) => {
      f.updater.install = async () => { throw new Error('installer failed'); };
    },
  };
  for (const [name, change] of Object.entries(cases)) {
    await t.test(name, async (t) => {
      const f = await fixture(t);
      const staged = await f.packageAt();
      const pending = { ...staged };
      await change(pending, f);
      await fs.writeFile(f.pendingFile, JSON.stringify(pending));
      assert.equal(await f.updater.applyAtStartup(), false);
      assert.equal(await exists(f.pendingFile), false);
      assert.equal(await exists(staged.dir), false);
      if (path.dirname(pending.dir) === f.home) assert.equal(await exists(pending.dir), true);
      assert.deepEqual(f.calls, []);
    });
  }
});

test('startup rechecks the macOS bundle before handing off', async (t) => {
  const f = await fixture(t, { platform: mac });
  const pending = await f.packageAt();
  await f.updater.savePending(pending);
  const verified = [];
  f.updater.verifyBundle = async (bundle, release) => {
    verified.push({ bundle, build: release.build });
    throw new Error('bundle build mismatch');
  };
  assert.equal(await f.updater.applyAtStartup(), false);
  assert.deepEqual(verified, [{ bundle: pending.bundle, build: pending.build }]);
  assert.equal(await exists(pending.dir), false);
  assert.equal(await exists(f.pendingFile), false);
});

function quitEvent() {
  return { prevented: false, preventDefault() { this.prevented = true; } };
}

test('user quit installs without reopening, shutdown leaves the update for startup', async (t) => {
  for (const shutdown of [false, true]) {
    await t.test(shutdown ? 'shutdown' : 'user quit', async (t) => {
      const f = await fixture(t);
      const pending = await f.packageAt();
      await f.updater.savePending(pending);
      let quit;
      const quitCalled = new Promise((resolve) => { quit = resolve; });
      const attempt = quitEvent();
      const final = quitEvent();
      f.updater.app.quit = () => {
        f.updater.beforeQuit(final);
        quit();
      };
      if (shutdown) f.updater.systemShutdown();
      f.updater.beforeQuit(attempt);
      assert.equal(attempt.prevented, !shutdown);
      if (!shutdown) await quitCalled;
      assert.equal(final.prevented, false);
      assert.deepEqual(f.calls, shutdown ? [] : [{ pending, target: 'installed-app', reopen: false }]);
      assert.equal(await exists(f.pendingFile), shutdown);
    });
  }
});

test('quit times out after 20 seconds and a late installer cannot take over', async (t) => {
  const { promise: finishStaging, resolve: staged } = Promise.withResolvers();
  const { promise: staging, resolve: started } = Promise.withResolvers();
  const { promise: finished, resolve: done } = Promise.withResolvers();
  const f = await fixture(t, {
    install: async (_pending, _target, { handoff, signal }) => {
      started();
      await finishStaging;
      assert.equal(signal.aborted, true);
      assert.equal(await handoff(() => assert.fail('late installer')), false);
    },
    changed() { if (!f.updater.applying && f.calls.length) done(); },
  });
  const pending = await f.packageAt();
  await f.updater.savePending(pending);
  const attempt = quitEvent();
  f.updater.beforeQuit(attempt);
  assert.equal(attempt.prevented, true);
  await staging;
  const repeated = quitEvent();
  f.updater.beforeQuit(repeated);
  assert.equal(repeated.prevented, true);
  f.clock.tick(19_999);
  assert.deepEqual(f.calls, []);
  f.clock.tick(1);
  assert.deepEqual(f.calls, ['quit']);
  staged();
  await finished;
  assert.equal(await exists(f.pendingFile), true);
  assert.equal(await exists(pending.file), true);
});

test('nudges respect start-time throttles while the six-hour timer stays scheduled', async (t) => {
  const record = { id: 'update-space' };
  const f = await fixture(t, { space: () => record });
  const checks = [];
  let checkDone;
  f.updater.downloadUpdate = async () => { checks.push(f.clock.now()); };
  const check = f.updater.check.bind(f.updater);
  f.updater.check = () => { checkDone = check(); return checkDone; };
  const fleet = (...builds) => f.updater.observeFleet(record, builds.map((latestBuild) => ({ latestBuild })));
  const start = f.clock.now();
  f.updater.start();
  f.updater.nudge('focus');
  f.clock.tick(4_999);
  assert.deepEqual(checks, []);
  f.clock.tick(1);
  await checkDone;
  const launch = start + 5_000;
  assert.deepEqual(checks, [launch]);

  f.clock.tick(10 * minute - 1);
  f.updater.nudge('resume');
  assert.deepEqual(checks, [launch]);
  f.clock.tick(1);
  f.updater.nudge('focus');
  await checkDone;
  const focus = launch + 10 * minute;
  assert.deepEqual(checks, [launch, focus]);

  fleet(23n, 25n);
  f.clock.tick(minute - 1);
  fleet(24n, 26n);
  assert.deepEqual(checks, [launch, focus]);
  f.clock.tick(1);
  fleet(26n, 25n);
  fleet(23n);
  f.updater.observeFleet({ id: 'other-space' }, [{ latestBuild: 99n }]);
  assert.deepEqual(checks, [launch, focus]);
  fleet(24n, 27n);
  await checkDone;
  assert.deepEqual(checks, [launch, focus, focus + minute]);

  f.clock.tick(6 * 60 * minute - 11 * minute);
  await checkDone;
  assert.deepEqual(checks, [launch, focus, focus + minute, launch + 6 * 60 * minute]);
  f.updater.stop();
  f.clock.tick(6 * 60 * minute);
  assert.equal(checks.length, 4);
});

test('checks keep the pending download, remove orphans and trim the installer log', async (t) => {
  const f = await fixture(t);
  const old = await f.packageAt();
  await f.updater.savePending(old);
  const pending = await f.packageAt();
  await f.updater.savePending(pending);
  assert.equal(await exists(old.dir), false);
  const stale = await f.packageAt();
  const log = path.join(f.root, 'install.log');
  await fs.writeFile(log, Buffer.alloc(256 * 1024 + 100));
  await f.updater.check();
  assert.equal(await exists(pending.dir), true);
  assert.equal(await exists(stale.dir), false);
  assert.ok((await fs.stat(log)).size < 256 * 1024);
  f.updater.build = pending.build;
  await f.updater.check();
  assert.equal(await exists(pending.dir), false);
  assert.equal(await exists(f.pendingFile), false);
});

test('visible windows never auto-apply and explicit apply always reopens', async (t) => {
  for (const visible of [true, false]) {
    await t.test(visible ? 'visible' : 'hidden', async (t) => {
      const f = await fixture(t);
      const pending = await f.packageAt();
      await f.updater.savePending(pending);
      await f.updater.visibilityChanged();
      assert.deepEqual(f.calls, []);
      f.visible(visible);
      assert.equal(await f.updater.apply(true), true);
      assert.deepEqual(f.calls, [{ pending, target: 'installed-app', reopen: true }, 'quit']);
      assert.equal(await exists(f.marker), false);
    });
  }
});

test('automatic apply writes a one-use marker only while the window stays hidden', async (t) => {
  const f = await fixture(t);
  const pending = await f.packageAt();
  await f.updater.savePending(pending);
  f.visible(false);
  const install = f.updater.install;
  f.updater.install = async (...args) => {
    f.visible(true);
    return install(...args);
  };
  await f.updater.visibilityChanged();
  assert.deepEqual(f.calls, []);
  assert.equal(await exists(f.marker), false);
  assert.equal(await exists(f.pendingFile), true);
  f.visible(false);
  f.updater.install = install;
  await f.updater.visibilityChanged();
  assert.deepEqual(f.calls, [{ pending, target: 'installed-app', reopen: true }, 'quit']);
  assert.equal(await fs.readFile(f.marker, 'utf8'), String(f.clock.now()));
  assert.equal(await f.updater.consumeStartHidden(), true);
  assert.equal(await f.updater.consumeStartHidden(), false);

  for (const value of [String(f.clock.now() - 10 * minute), String(f.clock.now() + 1), 'invalid']) {
    await fs.writeFile(f.marker, value);
    assert.equal(await f.updater.consumeStartHidden(), false);
    assert.equal(await exists(f.marker), false);
  }
});

test('an explicit request waits for a check without turning into a hidden restart', async (t) => {
  const f = await fixture(t);
  const pending = await f.packageAt();
  await f.updater.savePending(pending);
  const { promise: check, resolve: finish } = Promise.withResolvers();
  f.updater.downloadUpdate = () => check;
  void f.updater.check();
  f.visible(false);
  const applied = f.updater.apply(true);
  assert.deepEqual(f.calls, []);
  finish();
  assert.equal(await applied, true);
  assert.deepEqual(f.calls, [{ pending, target: 'installed-app', reopen: true }, 'quit']);
  assert.equal(await exists(f.marker), false);
});

function loadDesktop(file, globals) {
  const filename = path.resolve(__dirname, '../src', file);
  runInNewContext(readFileSync(filename, 'utf8'), { __dirname: path.dirname(filename), ...globals }, { filename });
}

function desktopMain({ startHidden = false, hasTray = true } = {}) {
  const page = 'bonfire-app://ui/';
  const windows = [];
  const notices = [];
  const handlers = new Map();
  const { promise: validating, resolve: beginValidation } = Promise.withResolvers();
  const { promise: startup, resolve: finishValidation } = Promise.withResolvers();
  const { promise: started, resolve: start } = Promise.withResolvers();
  let updater;
  const app = Object.assign(new EventEmitter(), {
    requestSingleInstanceLock: () => true, setAppUserModelId() {}, whenReady: async () => {},
    getPath: () => '/profile',
  });
  const electron = {
    app,
    BrowserWindow: class extends EventEmitter {
      constructor({ show }) {
        super();
        assert.equal(show, false);
        const webContents = new EventEmitter();
        Object.assign(webContents, { id: 1, mainFrame: { url: page }, setWindowOpenHandler() {}, send() {} });
        this.webContents = webContents;
        windows.push(this);
      }
      isDestroyed() { return false; }
      isMinimized() { return false; }
      isVisible() { return !!this.shown; }
      isFocused() { return !!this.focused; }
      show() { this.shown = true; this.emit('show'); }
      focus() { this.focused = true; this.emit('focus'); }
      async loadURL() {}
    },
    dialog: { showErrorBox() { assert.fail('unexpected desktop startup failure'); } },
    ipcMain: { handle: (channel, fn) => handlers.set(channel, fn), on() {} },
    Menu: { setApplicationMenu() {}, buildFromTemplate() {} },
    nativeImage: { createFromPath: () => ({ resize: () => ({ isEmpty: () => !hasTray }) }) },
    nativeTheme: new EventEmitter(),
    Notification: class extends EventEmitter {
      static isSupported() { return true; }
      show() { notices.push(this); }
      close() { this.closed = true; this.emit('close'); }
    },
    powerMonitor: Object.assign(new EventEmitter(), { getSystemIdleState: () => 'active' }),
    protocol: { registerSchemesAsPrivileged() {} },
    session: { fromPartition: () => ({
      setPermissionRequestHandler() {}, setPermissionCheckHandler() {},
      protocol: { handle() {} }, webRequest: { onBeforeRequest() {} },
    }) },
    Tray: class extends EventEmitter {
      setTitle() {}
      setToolTip() {}
      setContextMenu() {}
    },
  };
  const modules = {
    electron,
    './local-daemon.cjs': {
      defaultSpace() {},
      LocalDaemon: class {
        status = {};
        async refresh() {}
        view() {}
      },
    },
    './protocol.cjs': { page, serveUI() {} },
    './relay.cjs': { online: () => false },
    './sign-in.cjs': { SignIn: class {} },
    './spaces.cjs': { Spaces: class {
      active = null;
      records = [];
      async load() {}
      find() {}
      view() { return { spaces: [] }; }
    } },
    './updater.cjs': { Updater: class {
      constructor({ changed }) { updater = this; this.changed = changed; }
      async consumeStartHidden() { return startHidden; }
      applyAtStartup() { beginValidation(); return startup; }
      start() { start(); }
      nudge() {}
      async apply(explicit) { assert.equal(explicit, true); return true; }
    } },
  };
  loadDesktop('main.cjs', {
    AbortController, process, setInterval() {},
    require: (name) => name.startsWith('node:') ? require(name) : modules[name] ?? {},
  });
  return { windows, notices, handlers, validating, finishValidation, started, updater: () => updater };
}

test('main waits for startup apply before creating a window and honors hidden startup only with a tray', async (t) => {
  await t.test('startup install', async () => {
    const main = desktopMain();
    await Promise.race([main.validating, main.started]);
    assert.equal(main.windows.length, 0);
    main.finishValidation(true);
    await new Promise(setImmediate);
    assert.equal(main.windows.length, 0);
  });
  for (const hasTray of [true, false]) {
    await t.test(hasTray ? 'with tray' : 'without tray', async () => {
      const main = desktopMain({ startHidden: true, hasTray });
      await Promise.race([main.validating, main.started]);
      assert.equal(main.windows.length, 0);
      main.finishValidation(false);
      await main.started;
      await new Promise(setImmediate);
      assert.equal(main.windows.length, 1);
      assert.equal(main.windows[0].isVisible(), !hasTray);
    });
  }
});

test('main exposes update state, checks the IPC sender and only notifies visible unfocused windows', async () => {
  const main = desktopMain();
  await Promise.race([main.validating, main.started]);
  main.finishValidation(false);
  await main.started;
  await new Promise(setImmediate);
  const [win] = main.windows;
  const event = { sender: win.webContents, senderFrame: win.webContents.mainFrame };
  const bootstrap = () => main.handlers.get('desktop:bootstrap')(event);
  const apply = main.handlers.get('desktop:update-apply');
  const updater = main.updater();
  assert.equal((await bootstrap()).update, null);
  updater.pending = { build: 23 };
  updater.applying = false;
  assert.equal(win.isFocused(), true);
  updater.changed();
  assert.equal(main.notices.length, 0);
  win.focused = false;
  updater.changed();
  assert.equal(main.notices.length, 1);
  assert.equal((await bootstrap()).update.build, 23);
  updater.applying = true;
  updater.changed();
  assert.equal((await bootstrap()).update.applying, true);
  assert.equal(main.notices[0].closed, true);
  await assert.rejects(apply({ ...event, senderFrame: { url: event.senderFrame.url } }), /invalid desktop sender/);
  assert.equal(await apply(event), true);

  let bridge;
  loadDesktop('preload.cjs', { require: () => ({
    contextBridge: { exposeInMainWorld(_name, api) { bridge = api; } },
    ipcRenderer: { invoke: async (channel) => channel },
  }) });
  assert.equal(await bridge.applyUpdate(), 'desktop:update-apply');
});
