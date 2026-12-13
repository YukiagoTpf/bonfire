const assert = require('node:assert/strict');
const { execFileSync, spawn } = require('node:child_process');
const { once } = require('node:events');
const { mkdir, mkdtemp, readFile, realpath, rm, writeFile } = require('node:fs/promises');
const { connect, createServer } = require('node:net');
const path = require('node:path');
const { _electron } = require('../../web/node_modules/playwright');
const { expect } = require('../../web/node_modules/@playwright/test');
const jsQR = require('../../web/node_modules/jsqr');
const WebSocket = require('ws');
const { pairPost, verifiedAgent } = require('../src/network.cjs');

const binary = path.resolve(process.argv[2] ?? 'release/mac-arm64/Bonfire.app/Contents/MacOS/Bonfire');
const firelink = path.resolve('.cache/test/firelink');
const bonfire = path.resolve(path.dirname(binary), '../Resources/daemon/bonfire');
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

async function until(check, message) {
  for (let i = 0; i < 120; i++) {
    const result = await check();
    if (result) return result;
    await pause(100);
  }
  throw new Error(message);
}

function keepChild(proc, children) {
  const closed = new Promise((resolve) => {
    proc.once('close', resolve);
    proc.once('error', resolve);
  });
  children.push(async () => { if (proc.pid > 1) proc.kill('SIGTERM'); await closed; });
}

async function startHub(root, name, children, { hideDirect = false, link } = {}) {
  const probe = createServer();
  await new Promise((resolve) => probe.listen(0, '127.0.0.1', resolve));
  const listen = `127.0.0.1:${probe.address().port}`;
  await new Promise((resolve) => probe.close(resolve));
  let origin = `https://${listen}`;
  let stopDirect;
  if (hideDirect) {
    const sockets = new Set();
    const facade = createServer((client) => {
      const upstream = connect(Number(listen.split(':')[1]), '127.0.0.1');
      sockets.add(client);
      client.once('close', () => { sockets.delete(client); upstream.destroy(); });
      client.on('error', () => upstream.destroy());
      upstream.once('close', () => client.destroy());
      upstream.on('error', () => client.destroy());
      upstream.pipe(client).pipe(upstream);
    });
    facade.listen(0, '127.0.0.1');
    await once(facade, 'listening');
    origin = `https://127.0.0.1:${facade.address().port}`;
    stopDirect = async () => {
      if (!facade.listening) return;
      for (const socket of sockets) socket.destroy();
      await new Promise((resolve) => facade.close(resolve));
    };
    children.push(stopDirect);
  }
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
  const home = path.join(root, `${name}-home`);
  await mkdir(home);
  const env = { PATH: '/usr/bin:/bin', HOME: home, TMPDIR: root,
    BONFIRE_HOME: path.join(home, '.bonfire'), FIRELINK_LOG: 'debug' };
  const cli = (args) => execFileSync(firelink, args, { encoding: 'utf8', env });
  if (link) {
    const forward = path.join(root, 'fixture-tailcat');
    const address = path.join(root, 'fixture-tailcat-address');
    // The private endpoint is already on loopback. Stand in for tailcat's
    // process and report that endpoint only to this disposable Firelink.
    await writeFile(forward, `#!${process.execPath}
const ready = ${JSON.stringify(`# forwarding ${link.listen} -> remote localhost\n`)};
// Exit even if Firelink shuts down before it can signal the forwarder.
process.stderr.on('error', () => process.exit(0));
process.stderr.write(ready);
setInterval(() => process.stderr.write(ready), 100);
`, { mode: 0o700 });
    await writeFile(address, 'fixture-address\n', { mode: 0o600 });
    await writeFile(config, `[[links]]
name = "company"
url = "${link.pair.address}"
pin = "${link.pair.pin}"
relay = true
transport = "tailcat"
tailcat_bin = "${forward}"
tailcat_address_file = "${address}"
`, { flag: 'a' });
    cli(['link', 'add', '-config', config, 'company', link.linkCode()]);
  }
  const proc = spawn(firelink, ['serve', '-config', config], { env, stdio: ['ignore', 'ignore', 'pipe'] });
  let log = '';
  let spawnError;
  proc.once('error', (error) => { spawnError = error; });
  proc.stderr.on('data', (chunk) => { log += chunk; });
  keepChild(proc, children);
  await until(() => {
    if (spawnError) throw spawnError;
    if (proc.exitCode !== null || proc.signalCode !== null) throw new Error(log.trim());
    return /firelink serving/.test(log);
  }, `fixture hub ${name} failed to start`);
  const output = cli(['kindle', '-config', config, 'device', 'desktop-smoke']);
  const invite = new URL(output.match(/bonfire:\/\/kindle\?[^\s]+/u)[0]);
  return {
    listen, stopDirect,
    pair: { address: invite.searchParams.get('hub'), code: invite.searchParams.get('code'), pin: invite.searchParams.get('pin') },
    linkCode: () => {
      const out = cli(['link', 'token', '-config', config, '-relay', 'company']);
      const match = out.match(/^\s*firelink link add company (\S+)/m);
      assert.ok(match, 'fixture hub did not generate a relay link code');
      return match[1];
    },
    machineCode: (name) => {
      const out = execFileSync(firelink, ['kindle', '-config', config, 'machine', name], { encoding: 'utf8', env });
      const command = out.split('\n').map((line) => line.trim()).find((line) => /^bonfire kindle /.test(line));
      assert.ok(command, 'fixture hub did not generate a machine code');
      return command.split(/\s+/).at(-1).replace(/^['"]|['"]$/g, '');
    },
    connections: () => (log.match(/client connected[^\n]*platform=desktop/g) ?? []).length,
    drops: () => (log.match(/msg="link closed"[^\n]*\bkind=client\b/g) ?? []).length,
    relays: () => (log.match(/msg="relay closed"/g) ?? []).length,
  };
}

async function startDaemon(root, hub, children, name) {
  const home = path.join(root, 'native');
  const user = path.join(root, 'user');
  await mkdir(home);
  await mkdir(user);
  const env = { PATH: '/usr/bin:/bin', HOME: user, TMPDIR: root, BONFIRE_HOME: home,
    XDG_CONFIG_HOME: path.join(user, 'config'), HERDR_SOCKET_PATH: path.join(root, 'no-herdr.sock'),
    CLAUDE_CONFIG_DIR: path.join(user, 'claude'), CODEX_HOME: path.join(user, 'codex') };
  await writeFile(path.join(home, 'config.toml'), `auto_update = false
herdr_socket = "${env.HERDR_SOCKET_PATH}"
herdr_path = "${path.join(root, 'no-herdr')}"
[runtime]
enabled = true
`);
  assert.throws(() => execFileSync(bonfire, ['install', '--fresh'], { env, stdio: 'ignore' }), (e) => e.status === 1);
  const { address, pin } = hub.pair;
  execFileSync(bonfire, ['kindle', '-pin', pin, address, hub.machineCode(name)], { env, stdio: 'ignore' });
  const proc = spawn(bonfire, ['daemon'], { env, stdio: ['ignore', 'ignore', 'pipe'] });
  let log = '';
  proc.stderr.on('data', (chunk) => { log += chunk; });
  keepChild(proc, children);
  const read = () => JSON.parse(execFileSync(bonfire, ['status', '--json'], { encoding: 'utf8', env }));
  const identity = await until(() => { const status = read(); return status.ipc_reachable && status.machine_id && status; }, 'temporary daemon IPC did not start');
  assert.equal(identity.bonfire_home, home);
  assert.equal(identity.state, 'running');
  assert.ok(identity.version && identity.build > 0 && identity.agents);
  assert.ok(!Object.hasOwn(identity, 'token'));
  assert.equal(identity.hub_url, address);
  assert.equal(identity.pin, pin);
  await until(() => /connected to hub/.test(log), 'temporary daemon did not connect to the fixture hub');
  return { env, identity, read };
}

async function phoneProtocol() {
  const { create, fromBinary, toBinary } = await import('../../web/node_modules/@bufbuild/protobuf/dist/esm/index.js');
  const { build } = await import('../../web/node_modules/vite/dist/node/index.js');
  const [{ output: [bundle] }] = await build({
    configFile: false, logLevel: 'silent',
    build: { write: false, lib: { entry: path.resolve('../web/src/protocol/bonfire/v1/envelope_pb.ts'), formats: ['es'] } },
  });
  const { EnvelopeSchema } = await import('data:text/javascript;base64,' + Buffer.from(bundle.code).toString('base64'));
  return {
    encode: (value) => toBinary(EnvelopeSchema, create(EnvelopeSchema, value)),
    decode: (bytes) => fromBinary(EnvelopeSchema, bytes),
  };
}

async function phone(hub, children, wire) {
  const { address: origin, code, pin } = hub.pair;
  const { reply } = await pairPost({ origin, pin }, '/v1/pair', { code, platform: 'ios' }, { status: 200, timeout: 5_000 });
  assert.equal(reply.role, 'owner');
  const agent = verifiedAgent(pin);
  const url = new URL('/v1/client', origin);
  url.protocol = 'wss:';
  const ws = new WebSocket(url, { agent, headers: { Authorization: 'Bonfire ' + reply.token } });
  children.push(async () => { ws.terminate(); agent.destroy(); });
  const incoming = [];
  ws.on('message', (data) => incoming.push(wire.decode(data)));
  ws.on('error', () => {}); // The await below reports failures during connect.
  await once(ws, 'open');
  let id = 0n;
  const call = async (kind, value) => {
    const request = ++id;
    ws.send(wire.encode({ v: 1, id: request, body: { case: kind, value } }));
    const response = await until(() => incoming.find((item) => item.replyTo === request), 'owner client did not receive reply');
    assert.equal(response.error, undefined);
    return response.body;
  };
  const welcome = await call('clientHello', { protocolVersion: 1, platform: 'ios', deviceId: reply.device_id, capabilities: ['pair_requests'] });
  assert.ok(welcome.value.capabilities.includes('pair_requests'));
  return {
    get: async (requestId) => {
      const update = await until(() => incoming.find((item) => item.body.case === 'pairRequestsUpdate' &&
        item.body.value.pending.some((entry) => entry.requestId === requestId)), 'no owner update for desktop request');
      assert.ok(incoming.findIndex((item) => item.body.case === 'welcome') < incoming.indexOf(update));
      const info = await call('getPairRequest', { requestId });
      assert.equal(info.case, 'pairRequest');
      return info.value;
    },
    answer: async (requestId, approve) => {
      const answer = await call('answerPairRequest', { requestId, approve });
      assert.equal(answer.case, 'ok');
    },
  };
}

async function approvalLink(instance, window, hub) {
  await window.getByRole('heading', { name: '在手机上批准' }).waitFor();
  const qr = window.getByRole('img', { name: 'Bonfire 登录二维码' });
  const src = await qr.getAttribute('src');
  const png = await instance.evaluate(({ nativeImage }, data) => {
    const image = nativeImage.createFromDataURL(data);
    return { ...image.getSize(), bytes: image.toBitmap().toString('base64') };
  }, src);
  const scanned = jsQR(Uint8ClampedArray.from(Buffer.from(png.bytes, 'base64')), png.width, png.height);
  assert.ok(scanned, 'desktop QR is readable');
  const link = new URL(scanned.data);
  assert.equal(link.protocol, 'bonfire:');
  assert.equal(link.hostname, 'approve');
  assert.deepEqual([...link.searchParams.keys()], ['hub', 'req', 'code', 'pin']);
  assert.equal(link.searchParams.get('hub'), hub.pair.address);
  assert.equal(link.searchParams.get('pin'), hub.pair.pin);
  const code = link.searchParams.get('code');
  assert.match(code, /^[0-9]{4}$/);
  await window.getByText(code, { exact: true }).waitFor();
  return { id: link.searchParams.get('req'), code };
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
  const localName = 'desktop-smoke-local';
  const remoteName = 'desktop-smoke-remote';
  const children = [];
  let instance;
  let local;
  const open = async (env = local.env) => {
    instance = await _electron.launch({ executablePath: binary, env, args: [`--user-data-dir=${profile}`, '--use-mock-keychain'] });
    assert.equal(await instance.evaluate(({ app }) => app.getPath('userData')), profile);
    return instance.firstWindow();
  };
  const bootstrap = (window) => window.evaluate(() => window.bonfireDesktop.bootstrap());
  const switcher = (window) => window.getByRole('region', { name: '空间切换' });
  const switchTo = (window, space) => switcher(window).getByRole('button', { name: '切换到空间 ' + space }).click();
  const add = (window) => switcher(window).getByRole('button', { name: '添加 Firelink…' });
  const localButton = (window) => window.getByRole('button', { name: '本机', exact: true });
  const close = (window) => window.getByRole('dialog').getByRole('button', { name: '关闭', exact: true });
  try {
    const wire = await phoneProtocol();
    const beta = await startHub(root, 'desktop-beta', children, { hideDirect: true });
    const alpha = await startHub(root, 'desktop-alpha', children, { link: beta });
    const spareRoot = path.join(root, 'remote');
    await mkdir(spareRoot);
    await startDaemon(spareRoot, alpha, children, remoteName);
    local = await startDaemon(root, alpha, children, localName);
    const empty = await open();
    const request = await approvalLink(instance, empty, alpha);
    const shell = await instance.browserWindow(empty);
    assert.deepEqual(await shell.evaluate((win) => win.getWindowButtonPosition()), { x: 16, y: 16 });
    await shell.evaluate((win) => win.setSize(480, 640));
    for (const theme of ['dark', 'light']) {
      await empty.emulateMedia({ colorScheme: theme });
      await empty.waitForFunction((theme) => document.documentElement.dataset.theme === theme, theme);
      assert.ok(await empty.getByRole('button', { name: '用配对码登录', exact: true }).isVisible());
    }
    // An allowed URL goes to the system browser while the app denies the popup.
    await instance.evaluate(({ shell }) => { shell.openExternal = async () => {}; });
    assert.deepEqual(await empty.evaluate(() => [typeof require, typeof process, window.open('https://example.invalid')]),
      ['undefined', 'undefined', null]);
    assert.equal(await empty.evaluate(() => fetch('/v1/pair').then((r) => r.status)), 404);
    await localButton(empty).click();
    await empty.getByRole('dialog', { name: '本机' }).getByText('Bonfire 本机服务', { exact: true }).waitFor();
    await empty.keyboard.press('Escape');
    await empty.getByRole('dialog').waitFor({ state: 'hidden' });
    await empty.waitForFunction(() => document.activeElement?.textContent === '本机');
    await empty.getByRole('heading', { name: '在手机上批准' }).waitFor();
    console.log('Packaged app opened with only the restricted bridge');
    // The menu bar uses the monochrome template glyph with a Retina representation (ui-guidelines 8.15b).
    const trayImage = await instance.evaluate(({ nativeImage }) => {
      const image = nativeImage.createFromPath(`${process.resourcesPath}/ui/trayTemplate.png`);
      return { empty: image.isEmpty(), size: image.getSize(), scales: image.getScaleFactors() };
    });
    assert.equal(trayImage.empty, false, 'packaged app ships trayTemplate.png');
    assert.deepEqual(trayImage.size, { width: 11, height: 18 });
    assert.ok(trayImage.scales.includes(2), 'trayTemplate@2x.png is loaded with the template');
    console.log('Menu bar icon is the 18 pt template glyph with a @2x representation');

    const ownerA = await phone(alpha, children, wire);
    const localRequest = await ownerA.get(request.id);
    assert.equal(localRequest.origin, 2);
    assert.equal(localRequest.machineId, local.identity.machine_id);
    assert.equal(localRequest.matchCode, request.code);
    await ownerA.answer(request.id, false);
    await empty.getByText('手机拒绝了登录请求，可以重新申请').waitFor();
    await empty.getByRole('button', { name: '重新申请' }).click();
    const retry = await approvalLink(instance, empty, alpha);
    assert.notEqual(retry.id, request.id);
    assert.equal((await ownerA.get(retry.id)).machineId, local.identity.machine_id);
    const nextA = instance.waitForEvent('window');
    await ownerA.answer(retry.id, true);
    const a = await nextA;
    await empty.getByRole('heading', { name: '已登录 Firelink' }).waitFor();
    assert.equal(await shell.evaluate((win) => win.isVisible()), true);
    const aSession = await instance.browserWindow(a);
    await until(() => aSession.evaluate((win) => win.isVisible()), 'the approved space did not open');
    await add(a).waitFor();
    assert.equal(await switcher(a).count(), 1);
    const stateA = await bootstrap(a);
    assert.equal(stateA.current.label, 'desktop-alpha');
    assert.equal(stateA.current.id, local.identity.hub_id);
    assert.equal(stateA.local.machineId, local.identity.machine_id);
    await localButton(a).click();
    const localPanel = a.getByRole('dialog', { name: '本机', exact: true });
    await localPanel.getByText(localName, { exact: true }).waitFor();
    await localPanel.getByRole('button', { name: '新建会话', exact: true }).click();
    const launcher = a.getByRole('dialog', { name: '新建会话', exact: true });
    const destination = launcher.getByRole('combobox', { name: '电脑与 WSL', exact: true });
    await expect(destination).toHaveText(`本机 · ${localName}`);
    await destination.click();
    await a.getByRole('option', { name: remoteName, exact: true }).click();
    await expect(destination).toHaveText(remoteName);
    await launcher.getByRole('button', { name: '返回本机', exact: true }).click();
    await close(a).click();
    console.log('New-session picker defaulted to the local machine and accepted the remote machine');
    await until(alpha.connections, 'first hub did not receive the desktop Hello');
    const tagA = await persona(a, '#bf3400');
    console.log('Local daemon sign-in: QR decoded, owner denied and approved on retry, desktop connected over pinned TLS');

    await add(a).click();
    await a.getByRole('button', { name: '用配对码登录', exact: true }).click();
    assert.ok(await a.getByLabel('设备配对码').isVisible());
    await a.getByRole('button', { name: '用配对码登录', exact: true }).click();
    const requestNetworkSignIn = async () => {
      await a.getByLabel('Firelink 地址').fill(beta.pair.address);
      await a.getByRole('button', { name: '高级选项' }).click();
      await a.getByLabel('证书指纹（自签证书必填）').fill(beta.pair.pin);
      await a.getByRole('button', { name: '申请登录', exact: true }).click();
      return approvalLink(instance, a, beta);
    };
    const cancelled = await requestNetworkSignIn();
    await a.keyboard.press('Escape');
    await a.getByRole('dialog').waitFor({ state: 'hidden' });
    await a.waitForFunction(() => document.activeElement?.getAttribute('aria-label') === '添加 Firelink…');
    assert.equal(await Promise.race([
      a.evaluate((id) => window.bonfireDesktop.waitForSignIn(id), cancelled.id),
      pause(3_000).then(() => 'still waiting'),
    ]), 'expired');
    await add(a).click();
    const network = await requestNetworkSignIn();
    const ownerB = await phone(beta, children, wire);
    const networkRequest = await ownerB.get(network.id);
    assert.equal(networkRequest.origin, 1);
    assert.equal(networkRequest.machineId, '');
    assert.equal(networkRequest.matchCode, network.code);
    const nextB = instance.waitForEvent('window');
    await ownerB.answer(network.id, true);
    const b = await nextB;
    const bSession = await instance.browserWindow(b);
    await until(() => bSession.evaluate((win) => win.isVisible()), 'the second approved space did not open');
    console.log('Network sign-in: address and pin submitted, QR decoded, owner approved, desktop opened the new space');
    await switcher(b).waitFor();
    const stateB = await bootstrap(b);
    assert.equal(stateB.active, stateB.current.id);
    assert.equal(stateB.current.label, 'desktop-beta');
    assert.deepEqual(stateB.spaces.map((space) => space.label), ['desktop-alpha', 'desktop-beta']);
    await localButton(b).click();
    await b.getByRole('button', { name: '打开本机空间' }).waitFor();
    await close(b).click();
    await until(beta.connections, 'second hub did not receive the desktop Hello');
    const tagB = await persona(b, '#0010bf');
    assert.notEqual(tagA, tagB);
    assert.equal(await persona(a), tagA);
    const ids = await Promise.all([aSession, bSession].map((item) => item.evaluate((win) => win.id)));
    assert.equal(await instance.evaluate(({ BrowserWindow }, [aId, bId]) =>
      BrowserWindow.fromId(aId).webContents.session === BrowserWindow.fromId(bId).webContents.session, ids), false);
    assert.equal((await bootstrap(b)).relay, undefined);
    const directConnections = beta.connections();
    await beta.stopDirect();
    assert.throws(() => execFileSync('curl', ['--noproxy', '*', '--insecure', '--silent', '--max-time', '0.3', beta.pair.address], { stdio: 'ignore' }));
    await until(async () => (await bootstrap(b)).relay === 'desktop-alpha', 'company space did not fall back to the personal relay');
    assert.ok(beta.connections() > directConnections, 'company hub did not authenticate after its direct endpoint went down');
    assert.equal(await persona(b), tagB);
    await switcher(b).getByText('经desktop-alpha中转', { exact: true }).waitFor();
    console.log('Company direct endpoint refused connections; the packaged app used the real Firelink CONNECT relay for WSS and media');
    await bSession.evaluate((win) => win.setSize(480, 640));
    await switcher(b).getByRole('button', { name: '切换到空间 desktop-alpha' }).waitFor();
    await bSession.evaluate((win) => win.setSize(1320, 880));
    await switcher(b).waitFor();
    await switchTo(b, 'desktop-alpha');
    await until(async () => (await bootstrap(a)).active === stateA.current.id, 'active space did not switch');
    assert.equal(await persona(a), tagA);
    console.log('Both hubs stay separate, including identical authenticated avatar URLs');

    await instance.evaluate(({ powerMonitor }) => powerMonitor.emit('lock-screen'));
    await until(() => alpha.drops() && beta.drops(), 'locking did not disconnect both test hubs');
    await until(alpha.relays, 'personal hub did not close a real relay tunnel');
    assert.equal((await bootstrap(a)).focused, false);
    await instance.evaluate(({ powerMonitor }) => powerMonitor.emit('unlock-screen'));
    await until(() => alpha.connections() > 1, 'active space did not reconnect after unlocking');
    const url = `bonfire://warp/${stateB.current.id}/test-machine/test-env/test-session`;
    await instance.evaluate(({ app }, url) => app.emit('open-url', { preventDefault() {} }, url), url);
    await until(async () => (await bootstrap(b)).active === stateB.current.id, 'warp did not activate its hub');
    assert.equal((await bootstrap(b)).route, 'test-machine/test-env/test-session');
    await switchTo(b, 'desktop-alpha');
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

    await switchTo(a, 'desktop-beta');
    await until(async () => (await bootstrap(b)).active === stateB.current.id, 'other space selection did not persist');
    await instance.close();
    instance = undefined;
    assert.equal(local.read().state, 'running');
    const saved = JSON.parse(await readFile(path.join(profile, 'spaces.json'), 'utf8'));
    assert.equal(saved.active, stateB.current.id);
    assert.equal(saved.spaces.length, 2);
    assert.ok(saved.spaces.every((space) => space.sealed && !Object.hasOwn(space, 'token')));
    const cold = await open({ ...local.env, BONFIRE_HOME: path.join(root, 'unused-cold-home') });
    await until(async () => (await bootstrap(cold)).relay === 'desktop-alpha', 'cold start did not discover the hidden paired relay');
    assert.equal((await bootstrap(cold)).current.id, stateB.current.id);
    assert.equal(await persona(cold), tagB);
    await instance.close();
    instance = undefined;
    const restarted = await open();
    await switcher(restarted).waitFor();
    assert.equal((await bootstrap(restarted)).current.id, stateA.current.id);
    assert.equal(await persona(restarted), tagA);
    console.log('The daemon survived desktop quit and restart preferred its paired space over the previous remote space');
  } finally {
    try { await instance?.close(); } finally {
      await Promise.all(children.map((stop) => stop()));
      await rm(root, { recursive: true, force: true });
    }
  }
}

smoke().catch((error) => { console.error(error); process.exitCode = 1; });
