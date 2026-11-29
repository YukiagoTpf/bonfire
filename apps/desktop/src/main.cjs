const { app, BrowserWindow, dialog, ipcMain, Menu, nativeImage, powerMonitor, protocol, safeStorage, session, Tray } = require('electron');
const { randomUUID } = require('node:crypto');
const path = require('node:path');
const { defaultSpace, LocalDaemon } = require('./local-daemon.cjs');
const { clientSocket, maxFrame, redeem, verifiedAgent } = require('./network.cjs');
const { page, serveUI } = require('./protocol.cjs');
const { Spaces } = require('./spaces.cjs');

protocol.registerSchemesAsPrivileged([{
  scheme: 'bonfire-app', privileges: { standard: true, secure: true, supportFetchAPI: true, stream: true },
}]);

const contexts = new Map();
let visible = null;
let spaces;
let daemon;
let localPoll;
let quitting = false;
let ready = false;
let pairing = false;
let locked = false;
let sleeping = false;
let tray;
let incoming;
const validWireId = (id) => typeof id === 'string' && /^[a-f0-9-]{36}$/.test(id);

function withSender(event) {
  const context = contexts.get(event.sender.id);
  if (!context || context.retired || event.senderFrame !== event.sender.mainFrame || event.senderFrame.url !== page) {
    throw new Error('invalid desktop sender');
  }
  return context;
}

function state(context) {
  const view = spaces.view();
  return { ...view, current: view.spaces.find((space) => space.id === context.record?.id) ?? null,
    homeHub: daemon.status.machineId ? daemon.status.hubId : null, local: daemon.view(),
    route: context.route, focused: visible === context && available() && context.win.isFocused() };
}

function available() {
  return !quitting && !locked && !sleeping && !!visible?.win.isVisible() && !visible.win.isMinimized();
}

function publishState() {
  for (const context of contexts.values()) {
    if (!context.retired && !context.win.isDestroyed()) context.win.webContents.send('desktop:state', state(context));
  }
  refreshTray();
}

function retire(context) {
  context.retired = true;
  stopWire(context);
  context.agent?.destroy();
  context.session.clearStorageData().catch(() => {});
  context.win.destroy();
}

function stopWire(context) {
  const wire = context.wire;
  context.wire = null;
  context.connected = false;
  if (wire?.socket) wire.socket.terminate();
}

function parkWires() {
  for (const context of contexts.values()) {
    const wire = context.wire;
    stopWire(context);
    if (wire) emitWire(context, wire, { type: 'close', code: 1001 });
  }
  publishState();
}

function createSpaceWindow(record) {
  const isolated = session.fromPartition(`bonfire-space-${randomUUID()}`);
  isolated.setPermissionRequestHandler((_contents, _permission, answer) => answer(false));
  isolated.setPermissionCheckHandler(() => false);
  const win = new BrowserWindow({
    title: 'Bonfire', width: 1320, height: 880, minWidth: 480, minHeight: 520, show: false,
    webPreferences: {
      session: isolated, preload: path.join(__dirname, 'preload.cjs'), contextIsolation: true,
      sandbox: true, nodeIntegration: false, nodeIntegrationInSubFrames: false, webSecurity: true,
      webviewTag: false, navigateOnDragDrop: false, spellcheck: false, devTools: !app.isPackaged,
    },
  });
  const context = { win, session: isolated, record, agent: record && verifiedAgent(record.pin), wire: null, waiting: 0, connected: false };
  contexts.set(win.webContents.id, context);
  const id = win.webContents.id;
  const uiRoot = app.isPackaged ? path.join(process.resourcesPath, 'ui') : path.join(__dirname, '../resources/ui');
  isolated.protocol.handle('bonfire-app', serveUI(uiRoot, context, (item) => spaces.token(item)));
  isolated.webRequest.onBeforeRequest({ urls: ['<all_urls>'] }, (details, done) => {
    done({ cancel: !details.url.startsWith('bonfire-app://ui/') && !details.url.startsWith('blob:bonfire-app://ui/') &&
      !details.url.startsWith('data:') });
  });
  const wc = win.webContents;
  wc.on('will-navigate', (event) => event.preventDefault());
  wc.on('will-frame-navigate', (event) => event.preventDefault());
  wc.on('will-attach-webview', (event) => event.preventDefault());
  wc.setWindowOpenHandler(() => ({ action: 'deny' }));
  for (const event of ['focus', 'blur', 'restore', 'show']) win.on(event, publishState);
  win.on('minimize', () => { if (visible === context) parkWires(); });
  win.on('hide', publishState);
  win.on('close', (event) => {
    if (!quitting && tray) {
      event.preventDefault();
      win.hide();
      parkWires();
    }
  });
  win.on('closed', () => {
    context.retired = true;
    stopWire(context);
    context.agent?.destroy();
    contexts.delete(id);
    if (visible === context) visible = null;
  });
  context.loaded = win.loadURL(page).catch(() => {
    if (!context.retired) dialog.showErrorBox('Bonfire', '桌面界面无法加载');
  });
  return context;
}

function showSpace(id) {
  if (quitting) return;
  const record = id ? spaces.find(id) : null;
  if (id && !record) return;
  const target = [...contexts.values()].find((item) => !item.retired && item.record === record) ?? createSpaceWindow(record);
  if (visible && visible !== target && !visible.win.isDestroyed()) visible.win.hide();
  visible = target;
  void target.loaded.then(() => {
    if (visible !== target || target.retired) return;
    if (target.win.isMinimized()) target.win.restore();
    target.win.show();
    target.win.focus();
    publishState();
  });
  return target;
}

function emitWire(context, wire, body) {
  if (!context.retired && !context.win.isDestroyed()) context.win.webContents.send('desktop:wire', { id: wire.id, ...body });
}

async function startWire(context, id) {
  if (!validWireId(id) || !context.record || context.retired || spaces.find(context.record.id) !== context.record) return false;
  if (!available()) return false;
  stopWire(context);
  const wire = { id };
  context.wire = wire;
  try {
    const token = await spaces.token(context.record);
    if (context.wire !== wire || context.retired) return false;
    const socket = clientSocket(context.record, context.agent, token);
    wire.socket = socket;
    socket.on('open', () => { if (context.wire === wire) emitWire(context, wire, { type: 'open' }); });
    socket.on('error', () => {}); // close carries the actionable state to HubLink.
    socket.on('message', (data, binary) => {
      if (context.wire === wire && binary) emitWire(context, wire, { type: 'message', data: Uint8Array.from(data).buffer });
    });
    socket.on('close', (code) => {
      if (context.wire !== wire) return;
      context.wire = null;
      emitWire(context, wire, { type: 'close', code });
      if (code === 4410) void forget(context).catch(() => {});
    });
    return true;
  } catch {
    if (context.wire !== wire || context.retired) return false;
    context.wire = null;
    emitWire(context, wire, { type: 'close', code: 4401 });
    return true;
  }
}

async function forget(context) {
  if (!context.record || !(await spaces.forget(context.record.id, context.record)) || context.retired) return;
  const wasVisible = visible === context;
  retire(context);
  if (wasVisible) showSpace(spaces.active);
  publishState();
}

function handle(name, action) {
  ipcMain.handle(`desktop:${name}`, async (event, input) => action(withSender(event), input));
}

function registerBridge() {
  handle('bootstrap', state);
  handle('pair', async (_context, input) => {
    if (pairing) throw new Error('已有配对正在进行');
    pairing = true;
    try {
      await spaces.ready();
      const next = await redeem(input);
      const old = contexts.size && [...contexts.values()].find((c) => c.record?.id === next.id);
      await spaces.add(next);
      if (old) retire(old);
      showSpace(next.id);
      return spaces.view();
    } finally {
      pairing = false;
    }
  });
  handle('switch', async (_context, id) => {
    if (typeof id !== 'string') throw new Error('无效的 Firelink 空间');
    await spaces.activate(id);
    showSpace(id);
  });
  handle('forget', forget);
  handle('local-action', async (context, action) => {
    if (visible !== context || !available() || !context.win.isFocused()) throw new Error('请从当前窗口操作本机');
    try { await daemon.perform(action); } catch { throw new Error('操作未确认，请查看当前本机状态'); }
  });
  handle('connect', startWire);
  ipcMain.on('desktop:disconnect', (event, id) => {
    try {
      const context = withSender(event);
      if (context.wire?.id === id) stopWire(context);
    } catch {}
  });
  ipcMain.on('desktop:send', (event, id, data) => {
    try {
      const context = withSender(event);
      const wire = context.wire;
      if (wire?.id !== id || !wire.socket || wire.socket.readyState !== 1 ||
          !(data instanceof Uint8Array) || data.byteLength > maxFrame) return;
      if (wire.socket.bufferedAmount + data.byteLength > 8 * maxFrame) wire.socket.terminate();
      else wire.socket.send(data);
    } catch {}
  });
  ipcMain.on('desktop:connection', (event, connected, count, localWorking, localWaiting) => {
    try {
      const context = withSender(event);
      if (typeof connected !== 'boolean' || !Number.isSafeInteger(count) || count < 0 || count > 100_000) return;
      context.connected = connected;
      context.waiting = count;
      context.localAgents = [localWorking, localWaiting].every((n) => Number.isSafeInteger(n) && n >= 0 && n <= 100_000)
        ? { working: localWorking, waiting: localWaiting } : null;
      refreshTray();
    } catch {}
  });
}

function refreshTray() {
  if (!tray) return;
  const display = visible?.record?.label || 'Bonfire';
  const connected = available() && visible.connected;
  const count = visible?.waiting ?? 0;
  const status = connected ? (count ? `${count} 项等你` : '已连接') : (count ? `未连接 · 上次 ${count} 项等你` : '未连接');
  const local = daemon?.view();
  const machineState = { running: '运行中', stopped: '已停止', missing: '未安装', unknown: '状态待确认' }[local?.state] ?? '状态待确认';
  const localContext = [...contexts.values()].find((context) => !context.retired && context.connected && context.record?.id === local?.hubId);
  const agents = localContext?.localAgents ?? local?.agents;
  const localLine = `本机 · ${machineState}${agents ? ` · ${agents.working} 个工作中，${agents.waiting} 个等你` : ''}`;
  tray.setToolTip(`${localLine}\n${display} · ${status}`);
  const login = app.isPackaged ? app.getLoginItemSettings() : null;
  tray.setContextMenu(Menu.buildFromTemplate([
    { label: '打开 Bonfire', click: () => showSpace(spaces.active) },
    { label: localLine, enabled: false },
    { label: `${display} · ${status}`, enabled: false },
    ...(login ? [{ label: '登录时打开桌面端', type: 'checkbox', checked: login.openAtLogin, click: (item) => {
      try { app.setLoginItemSettings({ openAtLogin: item.checked }); }
      catch { dialog.showErrorBox('Bonfire', '无法更新桌面端登录项'); }
      refreshTray();
    } }] : []),
    { type: 'separator' },
    { label: '退出 Bonfire', click: () => app.quit() },
  ]));
}

function route(raw) {
  try {
    if (typeof raw !== 'string' || raw.length > 4096) return;
    const url = new URL(raw);
    if (url.protocol !== 'bonfire:' || url.host !== 'warp' || url.username || url.password || url.search || url.hash) return;
    const parts = url.pathname.slice(1).split('/').map(decodeURIComponent);
    if (parts.length !== 4 || parts.some((p) => !p || p.length > 200 || /[/\\\x00-\x1f\x7f]/.test(p))) return;
    const [hub, ...key] = parts;
    if (!ready) { incoming = raw; return; }
    if (!spaces.find(hub)) return;
    void spaces.activate(hub).then(() => {
      const target = showSpace(hub);
      if (!target) return;
      target.route = key.join('/');
      void target.loaded.then(() => {
        if (!target.retired) target.win.webContents.send('desktop:route', target.route);
      });
    }).catch(() => {});
  } catch {}
}

if (!app.requestSingleInstanceLock()) app.quit();
else {
  app.setAppUserModelId('app.bonfire.desktop');
  app.on('open-url', (event, url) => { event.preventDefault(); route(url); });
  app.on('second-instance', (_event, argv) => {
    const url = argv.find((arg) => arg.startsWith('bonfire://'));
    if (url) route(url); else if (ready) showSpace(spaces.active);
  });
  app.on('activate', () => { if (ready) showSpace(spaces.active); });
  app.on('before-quit', () => {
    quitting = true;
    clearInterval(localPoll);
    for (const context of contexts.values()) stopWire(context);
  });
  app.on('window-all-closed', () => { if (!tray) app.quit(); });
  void app.whenReady().then(async () => {
    const store = new Spaces(app.getPath('userData'), safeStorage);
    await store.load();
    spaces = store;
    const daemonDir = app.isPackaged ? path.join(process.resourcesPath, 'daemon')
      : path.join(__dirname, '../resources', process.platform === 'win32' ? 'daemon-win' : 'daemon-mac');
    daemon = new LocalDaemon(path.join(daemonDir, process.platform === 'win32' ? 'bonfire.exe' : 'bonfire'), publishState);
    await daemon.refresh();
    const initial = defaultSpace(spaces.view(), daemon.status);
    if (initial && initial !== spaces.active) await spaces.activate(initial);
    localPoll = setInterval(() => void daemon.refresh(), 8_000);
    Menu.setApplicationMenu(Menu.buildFromTemplate([
      ...(process.platform === 'darwin' ? [{ role: 'appMenu' }] : []),
      { role: 'editMenu' }, { role: 'windowMenu' },
    ]));
    registerBridge();
    powerMonitor.on('lock-screen', () => { locked = true; parkWires(); });
    powerMonitor.on('unlock-screen', () => { locked = false; publishState(); });
    powerMonitor.on('suspend', () => { sleeping = true; parkWires(); });
    powerMonitor.on('resume', () => { sleeping = false; publishState(); });
    const iconPath = app.isPackaged
      ? path.join(process.resourcesPath, 'ui', 'tray.png')
      : path.join(__dirname, '../resources/ui/tray.png');
    const icon = nativeImage.createFromPath(iconPath).resize({ width: 16, height: 16 });
    if (!icon.isEmpty()) {
      tray = new Tray(icon);
      tray.on('click', () => showSpace(spaces.active));
      refreshTray();
    }
    ready = true;
    showSpace(spaces.active);
    route(incoming ?? process.argv.find((arg) => arg.startsWith('bonfire://')));
  }).catch(() => {
    dialog.showErrorBox('Bonfire', '桌面账户数据无法打开');
    app.quit();
  });
}
