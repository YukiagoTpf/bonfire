const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const { createHash, X509Certificate } = require('node:crypto');
const fs = require('node:fs/promises');
const https = require('node:https');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const { WebSocketServer } = require('ws');
const { clientSocket, pairDetails, redeem, request, verifiedAgent } = require('../src/network.cjs');
const { mediaOperation } = require('../src/protocol.cjs');

test('parses only a fixed HTTPS origin and limits media paths', () => {
  assert.deepEqual(pairDetails({ address: 'hub.example.com', code: 'fixture', pin: '' }),
    { origin: 'https://hub.example.com', code: 'fixture', pin: '' });
  for (const address of ['http://hub.example.com', 'https://hub.example.com/other', 'https://user@hub.example.com']) {
    assert.throws(() => pairDetails({ address, code: 'fixture', pin: '' }));
  }
  const same = (suffix) => new URL(`bonfire-app://ui${suffix}`);
  assert.equal(mediaOperation(same('/v1/personas/fire_keeper'), 'PUT'), true);
  assert.equal(mediaOperation(same('/v1/client'), 'GET'), false);
  assert.equal(mediaOperation(same('/v1/blobs/' + 'a'.repeat(32)), 'POST'), false);
});

test('pins HTTPS before sending a pairing code or authorization and applies the same pin to WSS', async (t) => {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), 'bonfire-tls-'));
  t.after(() => fs.rm(root, { recursive: true, force: true }));
  const keyFile = path.join(root, 'key.pem');
  const certFile = path.join(root, 'cert.pem');
  execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-subj', '/CN=localhost',
    '-days', '1', '-keyout', keyFile, '-out', certFile], { stdio: 'ignore', windowsHide: true });
  const [key, cert] = await Promise.all([fs.readFile(keyFile), fs.readFile(certFile)]);
  let requests = 0;
  const server = https.createServer({ key, cert }, (req, res) => {
    requests++;
    if (req.url === '/redirect') {
      res.writeHead(302, { Location: '/v1/pair' }).end();
      return;
    }
    req.resume();
    res.end(JSON.stringify({ hub_id: 'fixture-hub', hub_name: 'Fixture', device_id: 'fixture-device',
      role: 'owner', token: 'test-token' }));
  });
  const wss = new WebSocketServer({ server, path: '/v1/client' });
  let authorization;
  wss.on('connection', (socket, req) => {
    authorization = req.headers.authorization;
    socket.close();
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => { wss.close(); server.close(); });
  const origin = `https://127.0.0.1:${server.address().port}`;
  const pin = `sha256:${createHash('sha256').update(new X509Certificate(cert).raw).digest('hex')}`;
  const unread = 'sha256:' + '0'.repeat(64);
  await assert.rejects(redeem({ address: origin, code: 'fixture', pin: unread }), /证书指纹/);
  await assert.rejects(redeem({ address: origin, code: 'fixture', pin: '' }));
  assert.equal(requests, 0);
  const space = await redeem({ address: origin, code: 'fixture', pin });
  assert.equal(space.id, 'fixture-hub');
  assert.equal(requests, 1);
  const wrong = verifiedAgent(unread);
  t.after(() => wrong.destroy());
  await new Promise((resolve, reject) => {
    const ws = clientSocket(space, wrong, space.token);
    ws.once('open', () => reject(new Error('bad pin connected')));
    ws.once('error', resolve);
  });
  assert.equal(authorization, undefined);
  const agent = verifiedAgent(pin);
  t.after(() => agent.destroy());
  await assert.rejects(request(origin, '/redirect', { agent }), /重定向/);
  assert.equal(requests, 2);
  await new Promise((resolve, reject) => {
    const ws = clientSocket(space, agent, space.token);
    ws.once('error', reject);
    ws.once('close', resolve);
  });
  assert.equal(authorization, 'Bonfire test-token');
});
