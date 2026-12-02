const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const { readFileSync } = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { runInNewContext } = require('node:vm');

function loadSource(file, globals, result = '') {
  const filename = path.resolve(__dirname, '../src', file);
  return runInNewContext(readFileSync(filename, 'utf8') + '\n' + result, {
    __dirname: path.dirname(filename), ...globals,
  }, { filename });
}

test('the preload returns only a path string for a user-provided File', () => {
  const dropped = new File(['fixture'], 'hello.txt');
  let bridge;
  loadSource('preload.cjs', {
    require(name) {
      assert.equal(name, 'electron');
      return {
        contextBridge: { exposeInMainWorld(key, api) {
          assert.equal(key, 'bonfireDesktop');
          bridge = api;
        } },
        webUtils: { getPathForFile(file) {
          if (!(file instanceof File)) throw new TypeError('expected a File');
          return file === dropped ? '/home/me/hello.txt' : '';
        } },
      };
    },
  });

  assert.equal(bridge.pathForFile(dropped), '/home/me/hello.txt');
  assert.equal(bridge.pathForFile(new File([], 'synthetic')), '');
  for (const input of [undefined, null, 42, '/home/me/hello.txt', { path: '/home/me/hello.txt' }, new Blob()]) {
    assert.equal(bridge.pathForFile(input), '');
  }
});

test('local machine identity is read-only, available when paired and scoped to trusted senders', async () => {
  const page = 'bonfire-app://ui/desktop.html';
  const mainFrame = { url: page };
  const sender = { id: 1, mainFrame };
  let event = { sender, senderFrame: mainFrame };
  const status = { state: 'running', hubId: 'home-hub', machineId: 'my-mac', hubURL: 'https://hub.example.com' };
  const handlers = new Map();
  const context = loadSource('main.cjs', {
    status,
    require(name) {
      if (name === 'electron') return {
        app: { requestSingleInstanceLock: () => false, quit() {} },
        protocol: { registerSchemesAsPrivileged() {} },
        ipcMain: { handle: (channel, handler) => handlers.set(channel, handler), on() {} },
      };
      if (name === './protocol.cjs') return { page };
      return {};
    },
  }, `
    daemon = { status };
    const context = {};
    contexts.set(1, context);
    registerBridge();
    context;
  `);
  let bridge;
  loadSource('preload.cjs', {
    require() {
      return {
        contextBridge: { exposeInMainWorld: (_key, api) => { bridge = api; } },
        ipcRenderer: { invoke: (channel) => handlers.get(channel)(event) },
      };
    },
  });

  const expected = { hubId: 'home-hub', machineId: 'my-mac' };
  const identity = await bridge.getLocalMachine();
  assert.deepEqual({ ...identity }, expected);
  identity.machineId = 'other';
  status.state = 'stopped';
  assert.deepEqual({ ...await bridge.getLocalMachine() }, expected);

  status.state = 'unknown';
  assert.equal(await bridge.getLocalMachine(), undefined);
  status.state = 'running';
  status.machineId = '';
  assert.equal(await bridge.getLocalMachine(), undefined);
  status.machineId = 'my-mac';
  status.hubId = '';
  assert.equal(await bridge.getLocalMachine(), undefined);
  status.hubId = 'home-hub';

  event = { sender, senderFrame: { url: page } };
  await assert.rejects(bridge.getLocalMachine(), /invalid desktop sender/);
  event = { sender, senderFrame: mainFrame };
  mainFrame.url = 'https://hub.example.com';
  await assert.rejects(bridge.getLocalMachine(), /invalid desktop sender/);
  mainFrame.url = page;
  context.retired = true;
  await assert.rejects(bridge.getLocalMachine(), /invalid desktop sender/);
});

test('space windows refuse navigation on drop and keep uploads scoped to their window and credentials', async () => {
  const records = [{ id: 'first' }, { id: 'second' }];
  let id = 0;
  let privileges;
  class Window extends EventEmitter {
    constructor(options) {
      super();
      this.preferences = options.webPreferences;
      this.webContents = new EventEmitter();
      this.webContents.id = ++id;
      this.webContents.send = () => {};
      this.webContents.setWindowOpenHandler = (handler) => { this.open = handler; };
    }
    isDestroyed() { return this.destroyed === true; }
    isVisible() { return false; }
    hide() { this.emit('hide'); }
    destroy() {
      this.destroyed = true;
      this.emit('closed');
    }
    loadURL() { return new Promise(() => {}); }
  }
  const electron = {
    app: Object.assign(new EventEmitter(), {
      requestSingleInstanceLock: () => true, setAppUserModelId() {}, whenReady: () => new Promise(() => {}),
    }),
    BrowserWindow: Window,
    session: { fromPartition: () => ({
      setPermissionRequestHandler() {}, setPermissionCheckHandler() {},
      clearStorageData: async () => {},
      protocol: { handle() {} },
      webRequest: { onBeforeRequest(_filter, handler) { this.beforeRequest = handler; } },
    }) },
    protocol: { registerSchemesAsPrivileged([scheme]) { privileges = scheme.privileges; } },
    nativeTheme: {},
  };
  const { createSpaceWindow, showSpace, savePairedSpace, retire } = loadSource('main.cjs', {
    AbortController, process, records, setTimeout() {},
    require(name) {
      if (name === 'electron') return electron;
      if (name.startsWith('node:')) return require(name);
      if (name === './network.cjs') return { verifiedAgent() {} };
      if (name === './protocol.cjs') return { serveUI() {} };
      if (name === './relay.cjs') return { online: () => false };
      return {};
    },
  }, `
    spaces = {
      find: (id) => records.find((record) => record.id === id),
      add: async (next) => { records[records.indexOf(spaces.find(next.id))] = next; },
      view: () => ({ spaces: [] }),
    };
    daemon = { status: {}, view() {} };
    signIn = { cancel() {} };
    ({ createSpaceWindow, showSpace, savePairedSpace, retire })
  `);

  assert.equal(privileges.supportFetchAPI, true);
  assert.equal(privileges.stream, true);
  const first = createSpaceWindow(records[0]);
  const signal = first.uploadController.signal;
  assert.equal(signal.aborted, false);
  assert.equal(showSpace('first'), first);
  const url = 'file:///home/me/dropped';
  const { win } = first;
  assert.equal(win.preferences.navigateOnDragDrop, false);
  for (const event of ['will-navigate', 'will-frame-navigate']) {
    let prevented = false;
    win.webContents.emit(event, { url, preventDefault() { prevented = true; } }, url);
    assert.equal(prevented, true, event);
  }
  assert.equal(win.open({ url }).action, 'deny');
  first.session.webRequest.beforeRequest({ url }, (decision) => assert.equal(decision.cancel, true));

  const second = showSpace('second');
  const secondSignal = second.uploadController.signal;
  assert.equal(signal.aborted, false);
  assert.equal(showSpace('first'), first);
  assert.equal(first.uploadController.signal, signal);
  assert.equal(secondSignal.aborted, false);

  const newRecord = { id: 'first' };
  await savePairedSpace(newRecord, first);
  assert.equal(signal.aborted, true);
  assert.equal(first.retired, undefined); // The old window can still show the approval.
  const replacement = showSpace('first');
  assert.equal(replacement.record, newRecord);
  assert.equal(replacement.uploadController.signal.aborted, false);

  second.win.destroy();
  assert.equal(secondSignal.aborted, true);
  retire(replacement);
  assert.equal(replacement.uploadController.signal.aborted, true);
});
