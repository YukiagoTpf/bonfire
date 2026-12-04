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

test('the preload sends links to the main process as strings only', async () => {
  let bridge;
  const calls = [];
  loadSource('preload.cjs', {
    require: () => ({
      contextBridge: { exposeInMainWorld(_key, api) { bridge = api; } },
      ipcRenderer: { invoke: async (...args) => { calls.push(args); return true; } },
    }),
  });
  assert.equal(await bridge.openExternal('https://example.com/'), true);
  await bridge.openExternal({ toString: () => 'http://127.0.0.1:1/' });
  assert.deepEqual(calls, [['desktop:open-external', 'https://example.com/'], ['desktop:open-external', 'http://127.0.0.1:1/']]);
});

test('the preload exposes pickFolder returning a directory path string or undefined', async () => {
  let bridge;
  let reply = '/home/me/acme-api';
  const calls = [];
  loadSource('preload.cjs', {
    require: () => ({
      contextBridge: { exposeInMainWorld(_key, api) { bridge = api; } },
      ipcRenderer: { invoke: async (...args) => { calls.push(args); return reply; } },
    }),
  });
  assert.equal(await bridge.pickFolder(), '/home/me/acme-api');
  reply = '';
  assert.equal(await bridge.pickFolder(), undefined);
  reply = undefined;
  assert.equal(await bridge.pickFolder(), undefined);
  assert.deepEqual(calls, [['desktop:pick-folder'], ['desktop:pick-folder'], ['desktop:pick-folder']]);
});

test('main registers desktop:pick-folder with openDirectory dialog gated to visible active window', async () => {
  const handlers = new Map();
  const dialogCalls = [];
  let dialogReply = { canceled: false, filePaths: ['/home/me/selected'] };
  const fakeWin = {
    id: 1,
    destroyed: false,
    visible: true,
    minimized: false,
    isDestroyed() { return this.destroyed; },
    isVisible() { return this.visible; },
    isMinimized() { return this.minimized; },
  };
  const fakeMainFrame = { url: 'bonfire-app://ui/desktop.html' };
  const activeContext = { win: fakeWin, retired: false };

  const handler = loadSource('main.cjs', {
    AbortController, process, setTimeout() {},
    fakeWin, handlers,
    require(name) {
      if (name === 'electron') {
        return {
          app: Object.assign(new EventEmitter(), {
            requestSingleInstanceLock: () => true,
            setAppUserModelId() {},
            whenReady: () => new Promise(() => {}),
          }),
          BrowserWindow: class {},
          dialog: {
            showOpenDialog: async (win, options) => {
              dialogCalls.push({ win, options });
              return dialogReply;
            },
          },
          ipcMain: {
            handle(channel, fn) { handlers.set(channel, fn); },
            on() {},
          },
          session: { fromPartition: () => ({}) },
          protocol: { registerSchemesAsPrivileged() {} },
          nativeTheme: {},
          shell: {},
        };
      }
      if (name.startsWith('node:')) return require(name);
      if (name === './network.cjs') return { verifiedAgent() {} };
      if (name === './protocol.cjs') return { page: fakeMainFrame.url, serveUI() {} };
      if (name === './relay.cjs') return { online: () => false };
      if (name === './links.cjs') return require('../src/links.cjs');
      return {};
    },
  }, `
    const activeContext = { win: fakeWin, retired: false };
    contexts.set(10, activeContext);
    visible = activeContext;
    registerBridge();
    ({ handler: handlers.get('desktop:pick-folder'), setVisible: (next) => { visible = next; }, activeContext })
  `);

  const validEvent = { sender: { id: 10, mainFrame: fakeMainFrame }, senderFrame: fakeMainFrame };
  assert.equal(await handler.handler(validEvent), '/home/me/selected');
  assert.equal(dialogCalls.length, 1);
  assert.equal(dialogCalls[0].win, fakeWin);
  assert.deepEqual(Array.from(dialogCalls[0].options.properties), ['openDirectory']);

  dialogReply = { canceled: true, filePaths: ['/home/me/ignored'] };
  assert.equal(await handler.handler(validEvent), undefined);

  handler.setVisible(null);
  dialogReply = { canceled: false, filePaths: ['/home/me/selected'] };
  assert.equal(await handler.handler(validEvent), undefined);
  assert.equal(dialogCalls.length, 2);

  await assert.rejects(
    handler.handler({ sender: { id: 99, mainFrame: fakeMainFrame }, senderFrame: fakeMainFrame }),
    /invalid desktop sender/,
  );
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
    shell: { openExternal: async (url) => { opened.push(url); } },
  };
  const opened = [];
  const { createSpaceWindow, showSpace, savePairedSpace, retire } = loadSource('main.cjs', {
    AbortController, process, records, setTimeout() {},
    require(name) {
      if (name === 'electron') return electron;
      if (name.startsWith('node:')) return require(name);
      if (name === './network.cjs') return { verifiedAgent() {} };
      if (name === './protocol.cjs') return { serveUI() {} };
      if (name === './relay.cjs') return { online: () => false };
      if (name === './links.cjs') return require('../src/links.cjs');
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
  for (const link of ['https://example.com/docs', 'http://127.0.0.1:8765/', 'javascript:alert(1)', 'bonfire-app://ui/x']) {
    assert.equal(win.open({ url: link }).action, 'deny', link);
  }
  await new Promise((resolve) => setImmediate(resolve));
  assert.deepEqual(opened, ['https://example.com/docs', 'http://127.0.0.1:8765/']);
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
