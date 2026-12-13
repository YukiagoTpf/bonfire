const { app, BrowserWindow, clipboard, dialog, ipcMain, Menu, nativeImage, nativeTheme, Notification, powerMonitor, protocol, safeStorage, session, shell, Tray } = require('electron');
const { randomUUID } = require('node:crypto');
const path = require('node:path');
const { externalURL } = require('./links.cjs');
const { defaultSpace, LocalDaemon } = require('./local-daemon.cjs');
const { connectSpace, maxFrame, redeem, verifiedAgent } = require('./network.cjs');
const { notificationState, notificationDetails, waitingBadge } = require('./notifications.cjs');
const { page, serveUI } = require('./protocol.cjs');
const { online, relayOffers, updateLinks } = require('./relay.cjs');
const { Spaces } = require('./spaces.cjs');
const { SignIn } = require('./sign-in.cjs');
const { Updater, updateSpace } = require('./updater.cjs');
const { relayMessage, desktopNotifyState } = require('../resources/relay/protocol.cjs');

protocol.registerSchemesAsPrivileged([{
  scheme: 'bonfire-app', privileges: { standard: true, secure: true, supportFetchAPI: true, stream: true },
}]);

const contexts = new Map();
let visible = null;
let spaces;
let daemon;
let signIn;
let localPoll;
let quitting = false;
let ready = false;
let pairing = false;
let locked = false;
let sleeping = false;
let tray;
let incoming;
let notificationFailed = false;
let updater;
let updateNotice;
const notices = new Set();
const validWireId = (id) => typeof id === 'string' && /^[a-f0-9-]{36}$/.test(id);
const signInFeedbackMs = 900;
const maxClipboardBytes = 1024 * 1024;

function titleBarOverlay() {
  // The window and title bar share --tray. Windows caption buttons use --text.
  return nativeTheme.shouldUseDarkColors
    ? { color: '#0d0d0c', symbolColor: '#f3f2ee', height: 44 }
    : { color: '#f1f0ec', symbolColor: '#171615', height: 44 };
}

function withSender(event) {
  const context = contexts.get(event.sender.id);
  if (!context || context.retired || event.senderFrame !== event.sender.mainFrame || event.senderFrame.url !== page) {
    throw new Error('invalid desktop sender');
  }
  return context;
}

function state(context) {
  const view = spaces.view();
  const attention = view.spaces.filter(({ id }) => {
    const target = spaceContext(spaces.find(id));
    if (online(target)) return target.waiting > 0;
    return offersFor(spaces.find(id)).some((offer) => offer.waiting > 0);
  }).map(({ id }) => id);
  return { ...view, current: view.spaces.find((space) => space.id === context.record?.id) ?? null,
    homeHub: daemon.status.machineId ? daemon.status.hubId : null, local: daemon.view(),
    localPairing: context.offerLocalPairing && !spaces.find(daemon.status.hubId)
      ? { address: daemon.status.hubURL ?? '', pin: daemon.status.pin ?? '' } : undefined,
    attention, relay: online(context) ? context.wire.relay?.label : undefined,
    update: updater?.pending ? { build: updater.pending.build, applying: updater.applying } : null,
    route: context.route, focused: visible === context && available() && context.win.isFocused() };
}

function spaceContext(record) {
  return [...contexts.values()].find((item) => !item.retired && item.record === record);
}

function offersFor(record) {
  return relayOffers(record, contexts.values(), (id) => spaces.find(id));
}

function available() {
  return !quitting && !locked && !sleeping && !!visible?.win.isVisible() && !visible.win.isMinimized();
}

function windowVisible() {
  const win = visible?.win;
  return !!win && !win.isDestroyed() && (visible.presenting || (win.isVisible() && !win.isMinimized()));
}

const updateLabel = (build) => `有新版本 build ${build}，重启更新`;

function updateChanged() {
  publishState();
  updateNotice?.close();
  updateNotice = null;
  const build = updater.pending?.build;
  if (!build || updater.applying || quitting || !windowVisible() || visible.win.isFocused() || !Notification.isSupported()) return;
  const notice = new Notification({ title: 'Bonfire', body: updateLabel(build), silent: true });
  updateNotice = notice;
  notice.once('click', () => {
    if (updater.pending?.build === build) void updater.apply(true);
  });
  const clear = () => { if (updateNotice === notice) updateNotice = null; };
  notice.once('close', clear);
  notice.once('failed', clear);
  notice.show();
}

function publishState() {
  if (updateNotice && (!windowVisible() || visible.win.isFocused())) updateNotice.close();
  for (const context of contexts.values()) {
    reportNotificationState(context);
    if (!context.retired && !context.win.isDestroyed()) context.win.webContents.send('desktop:state', state(context));
  }
  refreshTray();
}

function reportNotificationState(context) {
  const wire = context.wire;
  if (!wire?.supportsDesktopNotify || !online(context)) return;
  const win = visible?.win;
  const report = notificationState({
    online: true, enabled: spaces.desktopNotify.includes(context.record.id),
    supported: Notification.isSupported() && !notificationFailed, visible: win?.isVisible(),
    minimized: win?.isMinimized(), focused: win?.isFocused(), locked, sleeping, quitting,
  });
  const state = JSON.stringify(report);
  if (wire.notificationState !== state) {
    wire.notificationState = state;
    wire.socket.send(desktopNotifyState(report));
  }
}

function showNotification(context, payload) {
  if (!available() || visible.win.isFocused() || !spaces.desktopNotify.includes(context.record.id) || notificationFailed) return;
  const detail = notificationDetails(context.record, payload);
  if (!detail) return;
  const notice = new Notification(detail.options);
  if (notices.size >= 64) {
    const oldest = notices.values().next().value;
    notices.delete(oldest);
    oldest.close();
  }
  notices.add(notice);
  notice.once('click', () => { notices.delete(notice); route(detail.url, context.record); });
  notice.once('close', () => notices.delete(notice));
  notice.once('failed', () => {
    notices.delete(notice);
    notificationFailed = true;
    publishState();
  });
  notice.show();
}

function retire(context) {
  context.retired = true;
  context.uploadController.abort();
  signIn.cancel(context);
  stopWire(context);
  context.directAgent?.destroy();
  context.session.clearStorageData().catch(() => {});
  context.win.destroy();
}

function stopWire(context) {
  const wire = context.wire;
  context.wire = null;
  context.connected = false;
  wire?.controller.abort();
  if (wire?.relay) wire.agent.destroy();
  return wire;
}

function parkWires() {
  for (const context of contexts.values()) {
    reportNotificationState(context);
    const wire = stopWire(context);
    if (wire) emitWire(context, wire, { type: 'close', code: 1001 });
  }
  publishState();
}

function routeChanged() {
  // Dropping a source can also remove another space's ability to relay.
  let removed;
  do {
    removed = false;
    for (const context of contexts.values()) {
      if (context.wire?.eligible && !context.wire.eligible()) {
        emitWire(context, stopWire(context), { type: 'close', code: 1001 });
        removed = true;
      }
    }
  } while (removed);
  publishState();
}

function createSpaceWindow(record) {
  const isolated = session.fromPartition(`bonfire-space-${randomUUID()}`);
  isolated.setPermissionRequestHandler((_contents, _permission, answer) => answer(false));
  isolated.setPermissionCheckHandler(() => false);
  const overlay = titleBarOverlay();
  const win = new BrowserWindow({
    title: 'Bonfire', width: 1320, height: 880, minWidth: 480, minHeight: 520, show: false,
    backgroundColor: overlay.color,
    ...(process.platform === 'darwin' ? { titleBarStyle: 'hiddenInset', trafficLightPosition: { x: 16, y: 16 } } : {}),
    ...(process.platform === 'win32' ? { titleBarStyle: 'hidden', titleBarOverlay: overlay, autoHideMenuBar: true } : {}),
    webPreferences: {
      session: isolated, preload: path.join(__dirname, 'preload.cjs'), contextIsolation: true,
      sandbox: true, nodeIntegration: false, nodeIntegrationInSubFrames: false, webSecurity: true,
      webviewTag: false, navigateOnDragDrop: false, spellcheck: false, devTools: !app.isPackaged,
    },
  });
  const context = {
    win, session: isolated, record, directAgent: record && verifiedAgent(record.pin),
    wire: null, waiting: 0, connected: false, uploadController: new AbortController(),
  };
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
  wc.on('render-process-gone', () => {
    signIn.cancel(context);
    stopWire(context);
    routeChanged();
  });
  // The window never opens another window; web and mail links go to the system instead.
  wc.setWindowOpenHandler(({ url }) => {
    void openExternal(url);
    return { action: 'deny' };
  });
  for (const event of ['focus', 'blur', 'restore', 'show']) win.on(event, publishState);
  win.on('focus', () => { if (visible === context) updater?.nudge('focus'); });
  if (process.platform === 'win32') {
    for (const event of ['query-session-end', 'session-end']) win.on(event, () => updater?.systemShutdown());
  }
  win.on('minimize', () => {
    if (visible === context) parkWires();
    updater?.visibilityChanged();
  });
  win.on('hide', () => {
    publishState();
    updater?.visibilityChanged();
  });
  win.on('close', (event) => {
    if (!quitting && tray) {
      event.preventDefault();
      win.hide();
      parkWires();
    }
  });
  win.on('closed', () => {
    context.retired = true;
    context.uploadController.abort();
    signIn.cancel(context);
    stopWire(context);
    context.directAgent?.destroy();
    contexts.delete(id);
    if (visible === context) visible = null;
    if (!quitting) routeChanged();
    updater?.visibilityChanged();
  });
  context.loaded = win.loadURL(page).catch(() => {
    if (!quitting && !context.retired && !win.isDestroyed()) dialog.showErrorBox('Bonfire', '桌面界面无法加载');
  });
  return context;
}

function showSpace(id, startHidden = false) {
  if (quitting) return;
  const record = id ? spaces.find(id) : null;
  if (id && !record) return;
  const target = spaceContext(record) ?? createSpaceWindow(record);
  const previous = visible;
  target.presenting = !startHidden;
  visible = target;
  if (previous && previous !== target && !previous.win.isDestroyed()) previous.win.hide();
  if (startHidden) return target;
  void target.loaded.then(() => {
    target.presenting = false;
    if (quitting || visible !== target || target.retired) return;
    if (target.win.isMinimized()) target.win.restore();
    target.win.show();
    target.win.focus();
    // A saved space can need a relay that the user has not visited this run.
    for (const item of spaces.records) {
      if (!spaceContext(item)) createSpaceWindow(item);
    }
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
  if (stopWire(context)) routeChanged();
  const wire = { id, controller: new AbortController(), linked: new Map() };
  context.wire = wire;
  const { record } = context;
  let code = 4401;
  try {
    const token = await spaces.token(record);
    if (context.wire !== wire || context.retired) return false;
    code = await connectSpace(record, context.directAgent, token, {
      signal: wire.controller.signal,
      relays: () => offersFor(record).map(({ source }) => {
        const proxy = source.record;
        const sourceWire = source.wire;
        return {
          proxy,
          token: () => spaces.token(proxy),
          eligible: () => source.wire === sourceWire && online(source) && spaces.find(proxy.id) === proxy &&
            sourceWire.linked.get(record.id)?.relay === true,
        };
      }),
      open: (socket, route) => bindWire(context, wire, socket, route),
    });
  } catch {}
  if (code !== null && context.wire === wire) closeWire(context, wire, code);
  return true;
}

function bindWire(context, wire, socket, route) {
  Object.assign(wire, route, { socket });
  socket.once('close', (code) => { if (context.wire === wire) closeWire(context, wire, code); });
  if (route.eligible && !route.eligible()) {
    socket.terminate();
    return;
  }
  socket.on('message', (data, binary) => {
    if (context.wire !== wire || !binary) return;
    const info = relayMessage(data);
    if (info?.case === 'welcome' && !wire.welcomed && info.value.hubId === context.record.id) {
      wire.welcomed = true;
      wire.supportsSpaces = info.value.capabilities.includes('spaces');
      wire.supportsDesktopNotify = context.record.role === 'owner' &&
        info.value.deviceId === context.record.deviceId && info.value.capabilities.includes('desktop_notify');
      publishState();
    }
    if (info?.case === 'fleetUpdate' && wire.welcomed) {
      for (const batch of info.value.replay) updater?.observeFleet(context.record, batch.machines);
      updater?.observeFleet(context.record, info.value.machines);
      if (wire.supportsSpaces && updateLinks(wire, info.value)) routeChanged();
    }
    if (info?.case === 'desktopNotification') {
      if (wire.supportsDesktopNotify) showNotification(context, info.value);
      return;
    }
    emitWire(context, wire, { type: 'message', data: Uint8Array.from(data).buffer });
  });
  emitWire(context, wire, { type: 'open' });
}

function closeWire(context, wire, code) {
  stopWire(context);
  emitWire(context, wire, { type: 'close', code });
  routeChanged();
  if (code === 4410) void forget(context).catch(() => {});
}

async function forget(context) {
  if (!context.record || !(await spaces.forget(context.record.id, context.record)) || context.retired) return;
  const wasVisible = visible === context;
  retire(context);
  if (wasVisible) showSpace(spaces.active);
  publishState();
}

// Resolves true once the system took the link, false when it was refused or failed.
async function openExternal(raw) {
  const url = externalURL(raw);
  if (!url) return false;
  try {
    await shell.openExternal(url);
    return true;
  } catch {
    return false;
  }
}

function handle(name, action) {
  ipcMain.handle(`desktop:${name}`, async (event, input) => action(withSender(event), input));
}

async function savePairedSpace(next, approvalWindow) {
  const attempt = approvalWindow?.signInAttempt;
  await spaces.add(next);
  const current = spaces.find(next.id);
  let replaced = false;
  for (const context of contexts.values()) {
    if (!context.retired && context.record?.id === next.id && context.record !== current) {
      if (context === approvalWindow) {
        // Keep the approval visible briefly, but stop using the replaced credentials now.
        context.uploadController.abort();
        const wire = stopWire(context);
        if (wire) emitWire(context, wire, { type: 'close', code: 4401 });
        replaced = true;
      } else retire(context);
    }
  }
  if (approvalWindow) {
    // Load the next window behind the confirmation without overriding a space switch.
    const target = spaceContext(current) ?? createSpaceWindow(current);
    setTimeout(() => {
      void target.loaded.then(() => {
        const canPresent = !target.retired && visible === approvalWindow && available() && spaces.active === next.id;
        if (canPresent && (approvalWindow.signInAttempt === attempt || replaced)) showSpace(next.id);
        else if (!quitting) publishState();
        if (replaced && !approvalWindow.retired) retire(approvalWindow);
      });
    }, signInFeedbackMs);
  } else showSpace(next.id);
  return spaces.view();
}

function registerBridge() {
  handle('bootstrap', state);
  handle('update-apply', () => updater.apply(true));
  handle('pair', async (context, input) => {
    if (pairing) throw new Error('已有配对正在进行');
    context.offerLocalPairing = false;
    signIn.cancel();
    pairing = true;
    try {
      await spaces.ready();
      return await savePairedSpace(await redeem(input));
    } finally {
      pairing = false;
    }
  });
  handle('sign-in-start', (context, input) => {
    if (context !== visible || pairing) throw new Error('请从当前窗口申请登录');
    context.offerLocalPairing = false;
    context.signInAttempt = Symbol();
    return signIn.start(context, input);
  });
  handle('sign-in-wait', (context, id) => signIn.wait(context, id));
  handle('sign-in-cancel', (context) => {
    context.offerLocalPairing = false;
    context.signInAttempt = null;
    signIn.cancel(context);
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
  handle('open-external', (_context, url) => openExternal(url));
  ipcMain.handle('desktop:copy-text', async (event, text) => {
    try {
      withSender(event);
      if (typeof text !== 'string' || text.length > maxClipboardBytes || Buffer.byteLength(text) > maxClipboardBytes) return false;
      await clipboard.writeText(text);
      return true;
    } catch {
      return false;
    }
  });
  handle('pick-folder', async (context) => {
    if (visible !== context || context.retired || context.win.isDestroyed() || !context.win.isVisible() || context.win.isMinimized()) {
      return undefined;
    }
    const result = await dialog.showOpenDialog(context.win, { properties: ['openDirectory'] });
    if (result.canceled) return undefined;
    const chosen = result.filePaths?.[0];
    return typeof chosen === 'string' && chosen ? chosen : undefined;
  });
  handle('connect', startWire);
  ipcMain.on('desktop:disconnect', (event, id) => {
    try {
      const context = withSender(event);
      if (context.wire?.id === id) {
        stopWire(context);
        routeChanged();
      }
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
      const changed = context.waiting !== count;
      context.connected = connected;
      context.waiting = count;
      context.localAgents = [localWorking, localWaiting].every((n) => Number.isSafeInteger(n) && n >= 0 && n <= 100_000)
        ? { working: localWorking, waiting: localWaiting } : null;
      reportNotificationState(context);
      if (changed) publishState();
      else refreshTray();
    } catch {}
  });
}

/**
 * The tray image. macOS: the monochrome template glyph (with its @2x sibling) so the menu bar tints it like the
 * system icons (ui-guidelines 8.15b). Elsewhere, or if the template is missing: the colour app icon at 16 px.
 */
function trayIcon(uiDir) {
  if (process.platform === 'darwin') {
    const template = nativeImage.createFromPath(path.join(uiDir, 'trayTemplate.png'));
    if (!template.isEmpty()) {
      template.setTemplateImage(true);
      return template;
    }
  }
  return nativeImage.createFromPath(path.join(uiDir, 'tray.png')).resize({ width: 16, height: 16 });
}

function refreshTray() {
  if (!tray) return;
  const entries = spaces.records.map((record) => {
    const context = spaceContext(record);
    const badge = waitingBadge(online(context), context?.waiting ?? 0, offersFor(record));
    const enabled = spaces.desktopNotify.includes(record.id);
    return { record, ...badge, enabled, supported: context?.wire?.supportsDesktopNotify && Notification.isSupported() };
  });
  const local = daemon?.view();
  const machineState = { running: '运行中', stopped: '已停止', missing: '未安装', unknown: '状态待确认' }[local?.state] ?? '状态待确认';
  const localContext = [...contexts.values()].find((context) => !context.retired && context.connected && context.record?.id === local?.hubId);
  const agents = localContext?.localAgents ?? local?.agents;
  const localLine = `本机 · ${machineState}${agents ? ` · ${agents.working} 个工作中，${agents.waiting} 个待处理` : ''}`;
  tray.setToolTip([localLine, ...entries.map(({ record, status }) => `${record.label} · ${status}`)].join('\n'));
  if (process.platform === 'darwin') {
    const count = entries.reduce((sum, entry) => sum + entry.count, 0);
    tray.setTitle(count ? ` ${count}` : '');
  }
  const login = app.isPackaged ? app.getLoginItemSettings() : null;
  tray.setContextMenu(Menu.buildFromTemplate([
    { label: '打开 Bonfire', click: () => showSpace(spaces.active) },
    ...(updater?.pending ? [{ label: updateLabel(updater.pending.build), enabled: !updater.applying,
      click: () => void updater.apply(true) }] : []),
    { label: localLine, enabled: false },
    ...entries.map(({ record, status, enabled, supported }) => ({
      label: `${record.label} · ${status}`,
      submenu: [
        { label: '打开空间', click: () => void spaces.activate(record.id).then(() => showSpace(record.id)).catch(() => {}) },
        ...(enabled || supported ? [{
          label: '优先桌面通知', id: `desktop-notify:${record.id}`, type: 'checkbox', checked: enabled,
          click: (item) => {
            if (item.checked) notificationFailed = false;
            void spaces.setDesktopNotify(record, item.checked).then(publishState).catch(() => {
              refreshTray();
              dialog.showErrorBox('Bonfire', '无法保存桌面通知设置');
            });
          },
        }] : []),
      ],
    })),
    ...(login ? [{ label: '登录时打开桌面端', type: 'checkbox', checked: login.openAtLogin, click: (item) => {
      try { app.setLoginItemSettings({ openAtLogin: item.checked }); }
      catch { dialog.showErrorBox('Bonfire', '无法更新桌面端登录项'); }
      refreshTray();
    } }] : []),
    { type: 'separator' },
    { label: '退出 Bonfire', click: () => app.quit() },
  ]));
}

function route(raw, expected) {
  try {
    if (typeof raw !== 'string' || raw.length > 4096) return;
    const url = new URL(raw);
    if (url.protocol !== 'bonfire:' || url.host !== 'warp' || url.username || url.password || url.search || url.hash) return;
    const parts = url.pathname.slice(1).split('/').map(decodeURIComponent);
    if (parts.length !== 4 || parts.some((p) => !p || p.length > 200 || /[/\\\x00-\x1f\x7f]/.test(p))) return;
    const [hub, ...key] = parts;
    if (!ready) { incoming = raw; return; }
    const record = spaces.find(hub);
    if (!record || (expected && record !== expected)) return;
    void spaces.activate(hub).then(() => {
      if (spaces.find(hub) !== record) return;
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
  app.on('before-quit', (event) => {
    updater?.beforeQuit(event);
    if (quitting) return;
    quitting = true;
    signIn?.cancel();
    clearInterval(localPoll);
    updater?.stop();
    updateNotice?.close();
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
    signIn = new SignIn(daemon, savePairedSpace, (id) => spaces.find(id), () => spaces.ready());
    updater = new Updater({
      app, space: () => updateSpace(spaces, daemon.status), token: (record) => spaces.token(record),
      windowVisible, changed: updateChanged, canAutoApply: () => !!tray && !quitting,
    });
    powerMonitor.on('shutdown', () => updater.systemShutdown());
    const startHidden = await updater.consumeStartHidden();
    if (quitting) return;
    if (await updater.applyAtStartup() || quitting) return;
    nativeTheme.on('updated', () => {
      const overlay = titleBarOverlay();
      for (const { win } of contexts.values()) {
        if (win.isDestroyed()) continue;
        win.setBackgroundColor(overlay.color);
        if (process.platform === 'win32') win.setTitleBarOverlay(overlay);
      }
    });
    await daemon.refresh();
    const initial = defaultSpace(spaces.view(), daemon.status);
    if (initial && initial !== spaces.active) await spaces.activate(initial);
    if (quitting) return;
    localPoll = setInterval(() => void daemon.refresh(), 8_000);
    Menu.setApplicationMenu(Menu.buildFromTemplate([
      ...(process.platform === 'darwin' ? [{ role: 'appMenu' }] : []),
      { role: 'editMenu' }, { role: 'windowMenu' },
    ]));
    registerBridge();
    locked = powerMonitor.getSystemIdleState(1) === 'locked';
    powerMonitor.on('lock-screen', () => { locked = true; parkWires(); });
    powerMonitor.on('unlock-screen', () => { locked = false; publishState(); });
    powerMonitor.on('suspend', () => { sleeping = true; parkWires(); });
    powerMonitor.on('resume', () => { sleeping = false; publishState(); updater.nudge('resume'); });
    const uiDir = app.isPackaged ? path.join(process.resourcesPath, 'ui') : path.join(__dirname, '../resources/ui');
    const icon = trayIcon(uiDir);
    if (!icon.isEmpty()) {
      tray = new Tray(icon);
      tray.on('click', () => showSpace(spaces.active));
      refreshTray();
    }
    ready = true;
    const initialWindow = showSpace(spaces.active, startHidden && !!tray);
    initialWindow.offerLocalPairing = !!daemon.status.machineId && !!daemon.status.hubId && !spaces.find(daemon.status.hubId);
    route(incoming ?? process.argv.find((arg) => arg.startsWith('bonfire://')));
    updater.start();
  }).catch(() => {
    dialog.showErrorBox('Bonfire', '桌面账户数据无法打开');
    app.quit();
  });
}
