const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const { createHash, X509Certificate } = require('node:crypto');
const { once } = require('node:events');
const fs = require('node:fs/promises');
const https = require('node:https');
const net = require('node:net');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const { WebSocketServer } = require('ws');
const { connectSpace, request, verifiedAgent } = require('../src/network.cjs');
const { relayOffers, updateLinks } = require('../src/relay.cjs');

const badPin = 'sha256:' + '0'.repeat(64);
const targetToken = 'target-token';
const proxyToken = 'proxy-token';

async function certificate(root, host) {
  const key = path.join(root, host + '.key');
  const cert = path.join(root, host + '.pem');
  execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-subj', '/CN=' + host,
    '-addext', 'subjectAltName=DNS:' + host + ',IP:127.0.0.1', '-days', '1', '-keyout', key, '-out', cert],
  { stdio: 'ignore', windowsHide: true });
  const pem = await fs.readFile(cert);
  const digest = createHash('sha256').update(new X509Certificate(pem).raw).digest('hex');
  return { key: await fs.readFile(key), cert: pem, pin: 'sha256:' + digest };
}

async function listen(t, server) {
  const sockets = new Set();
  server.on('connection', (socket) => {
    sockets.add(socket);
    socket.once('close', () => sockets.delete(socket));
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => {
    for (const socket of sockets) socket.destroy();
    server.close();
  });
  return server.address().port;
}

test('tries direct first; relays WSS and media with distinct credentials and host checks', async (t) => {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), 'bonfire-connect-'));
  t.after(() => fs.rm(root, { recursive: true, force: true }));
  const [targetCert, proxyCert] = await Promise.all([
    certificate(root, 'target.example.invalid'), certificate(root, 'proxy.example.invalid'),
  ]);
  const tunnel = [];
  const inner = [];
  const targetServer = https.createServer(targetCert, (req, res) => {
    inner.push({ path: req.url, headers: req.headers, name: req.socket.servername });
    res.end('target avatar');
  });
  const wss = new WebSocketServer({ server: targetServer, path: '/v1/client' });
  wss.on('connection', (_socket, req) => inner.push({ path: req.url, headers: req.headers, name: req.socket.servername }));
  t.after(() => wss.close());
  const targetPort = await listen(t, targetServer);
  const proxyServer = https.createServer(proxyCert);
  proxyServer.on('connect', (req, client, head) => {
    tunnel.push({ method: req.method, authority: req.url, version: req.httpVersion, headers: req.headers });
    assert.equal(head.length, 0);
    const upstream = net.connect(targetPort, '127.0.0.1', () => {
      if (client.destroyed) { upstream.destroy(); return; }
      client.write('HTTP/1.1 200 Connection Established\r\n\r\n');
      upstream.pipe(client).pipe(upstream);
    });
    client.once('close', () => upstream.destroy());
    upstream.once('close', () => client.destroy());
    client.on('error', () => upstream.destroy());
    upstream.on('error', () => client.destroy());
  });
  const proxyPort = await listen(t, proxyServer);
  const proxy = { id: 'proxy', origin: 'https://127.0.0.1:' + proxyPort, pin: proxyCert.pin, deviceId: 'proxy-device' };
  const target = { id: 'target', origin: 'https://target.example.invalid:' + targetPort, pin: targetCert.pin };
  const direct = verifiedAgent(targetCert.pin);
  const order = [];
  const unavailable = new https.Agent({
    lookup: (_host, _options, done) => {
      order.push('direct');
      done(Object.assign(new Error('direct connection refused'), { code: 'ENOTFOUND' }));
    },
  });
  t.after(() => { direct.destroy(); unavailable.destroy(); });

  async function dial(space, agent, source = proxy) {
    let result;
    const controller = new AbortController();
    try {
      const code = await connectSpace(space, agent, targetToken, {
        signal: controller.signal,
        relays: () => {
          order.push('relay');
          return [{ proxy: source, token: async () => proxyToken, eligible: () => true }];
        },
        open: (socket, route) => { result = { socket, ...route }; },
      });
      if (result) t.after(() => { controller.abort(); result.relay && result.agent.destroy(); });
      return { code, ...result };
    } catch (error) {
      controller.abort();
      throw error;
    }
  }

  const live = await dial({ ...target, origin: 'https://127.0.0.1:' + targetPort }, direct);
  assert.equal(live.code, null);
  assert.equal(live.relay, undefined);
  assert.deepEqual(order, []);
  assert.deepEqual(tunnel, []);
  assert.equal(inner.length, 1);

  assert.equal((await dial(target, unavailable, { ...proxy, pin: badPin })).code, 1006);
  assert.deepEqual(tunnel, [], 'a bad outer pin must stop CONNECT and its credentials');
  assert.equal((await dial({ ...target, pin: badPin }, unavailable)).code, 1006);
  assert.equal((await dial({ ...target, origin: 'https://wrong.example.invalid:' + targetPort }, unavailable)).code, 1006);
  assert.equal(inner.length, 1, 'neither a bad inner pin nor a wrong hostname may send an HTTP header');

  const relayed = await dial(target, unavailable);
  assert.equal(relayed.code, null);
  assert.equal(relayed.relay, proxy);
  assert.deepEqual(order, ['direct', 'relay', 'direct', 'relay', 'direct', 'relay', 'direct', 'relay']);
  const res = await request(target.origin, '/v1/personas/fire_keeper', {
    agent: relayed.agent, headers: { Authorization: 'Bonfire ' + targetToken },
  });
  const chunks = [];
  for await (const chunk of res) chunks.push(chunk);
  assert.equal(Buffer.concat(chunks).toString(), 'target avatar');
  assert.equal(tunnel.length, 4);
  assert.deepEqual(tunnel.map((entry) => entry.authority), [
    'target.example.invalid:' + targetPort, 'wrong.example.invalid:' + targetPort,
    'target.example.invalid:' + targetPort, 'target.example.invalid:' + targetPort,
  ]);
  for (const entry of tunnel) {
    assert.equal(entry.method, 'CONNECT');
    assert.equal(entry.version, '1.1');
    assert.equal(entry.headers['proxy-authorization'], 'Basic ' + Buffer.from(proxy.deviceId + ':' + proxyToken).toString('base64'));
    assert.equal(entry.headers.authorization, undefined);
  }
  assert.deepEqual(inner.slice(1).map(({ path, name, headers }) => [path, name, headers.authorization, headers['proxy-authorization']]), [
    ['/v1/client', 'target.example.invalid', 'Bonfire ' + targetToken, undefined],
    ['/v1/personas/fire_keeper', 'target.example.invalid', 'Bonfire ' + targetToken, undefined],
  ]);
});

test('only a paired, online source advertising this target can provide a relay or an offline red dot', () => {
  const target = { id: 'target' };
  const source = { id: 'source' };
  const records = new Map([[target.id, target], [source.id, source]]);
  const wire = { welcomed: true, socket: { readyState: 1 }, linked: new Map() };
  const context = { record: source, wire };
  const offers = () => relayOffers(target, [context], (id) => records.get(id));
  wire.linked.set('other', { relay: true, waiting: 10 });
  assert.deepEqual(offers(), []);
  wire.linked.set(target.id, { relay: false, waiting: 2 });
  assert.deepEqual(offers(), []);
  wire.linked.set(target.id, { relay: true, waiting: 2 });
  assert.deepEqual(offers(), [{ source: context, waiting: 2 }]);
  wire.welcomed = false;
  assert.deepEqual(offers(), []);
  wire.welcomed = true;
  wire.socket.readyState = 2;
  assert.deepEqual(offers(), []);
  wire.socket.readyState = 1;
  records.set(source.id, { ...source });
  assert.deepEqual(offers(), []);
});

test('fleet deltas preserve absent links and replace the list when supplied', () => {
  const wire = { linked: new Map() };
  assert.equal(updateLinks(wire, { full: true, spaces: [{ hubId: 'target', relay: true, waiting: 2 }] }), true);
  assert.equal(updateLinks(wire, { full: false, spaces: [] }), false);
  assert.equal(wire.linked.get('target').waiting, 2);
  assert.equal(updateLinks(wire, { full: false, spaces: [{ hubId: 'other', relay: true, waiting: 3 }] }), true);
  assert.deepEqual([...wire.linked.keys()], ['other']);
  assert.equal(updateLinks(wire, { full: false, replaceSpaces: true, spaces: [] }), true);
  assert.equal(wire.linked.size, 0);
  assert.equal(updateLinks(wire, { full: false, spaces: [{ hubId: 'next', relay: true }] }), true);
  assert.equal(updateLinks(wire, { full: true, spaces: [] }), true);
  assert.equal(wire.linked.size, 0);
});
