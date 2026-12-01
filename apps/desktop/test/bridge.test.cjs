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

test('space windows refuse navigation and opening on drop, and abort uploads on switch', () => {
  const records = [{ id: 'first' }, { id: 'second' }];
  let id = 0;
  let privileges;
  class Window extends EventEmitter {
    constructor(options) {
      super();
      this.preferences = options.webPreferences;
      this.webContents = new EventEmitter();
      this.webContents.id = ++id;
      this.webContents.setWindowOpenHandler = (handler) => { this.open = handler; };
    }
    isDestroyed() { return false; }
    hide() {}
    loadURL() { return new Promise(() => {}); }
  }
  const electron = {
    app: Object.assign(new EventEmitter(), {
      requestSingleInstanceLock: () => true, setAppUserModelId() {}, whenReady: () => new Promise(() => {}),
    }),
    BrowserWindow: Window,
    session: { fromPartition: () => ({
      setPermissionRequestHandler() {}, setPermissionCheckHandler() {},
      protocol: { handle() {} },
      webRequest: { onBeforeRequest(_filter, handler) { this.beforeRequest = handler; } },
    }) },
    protocol: { registerSchemesAsPrivileged([scheme]) { privileges = scheme.privileges; } },
    nativeTheme: {},
  };
  const showSpace = loadSource('main.cjs', {
    AbortController, process, records,
    require(name) {
      if (name === 'electron') return electron;
      if (name.startsWith('node:')) return require(name);
      if (name === './network.cjs') return { verifiedAgent() {} };
      if (name === './protocol.cjs') return { serveUI() {} };
      return {};
    },
  }, 'spaces = { find: (id) => records.find((record) => record.id === id) }; showSpace');

  assert.equal(privileges.supportFetchAPI, true);
  assert.equal(privileges.stream, true);
  const first = showSpace('first');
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

  const signal = first.uploadController.signal;
  assert.equal(signal.aborted, false);
  const second = showSpace('second');
  assert.equal(signal.aborted, true);
  assert.equal(second.uploadController.signal.aborted, false);
  assert.equal(showSpace('first'), first);
  assert.equal(second.uploadController.signal.aborted, true);
  assert.equal(first.uploadController.signal.aborted, false);
});
