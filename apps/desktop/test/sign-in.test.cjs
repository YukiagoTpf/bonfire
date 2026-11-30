const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const { createHash, X509Certificate } = require('node:crypto');
const fs = require('node:fs/promises');
const https = require('node:https');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const { SignIn } = require('../src/sign-in.cjs');

test('sign-in keeps the wait secret in main, verifies TLS and falls back on a legacy hub', async (t) => {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), 'bonfire-sign-in-'));
  t.after(() => fs.rm(root, { recursive: true, force: true }));
  const keyFile = path.join(root, 'key.pem');
  const certFile = path.join(root, 'cert.pem');
  execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-subj', '/CN=localhost',
    '-days', '1', '-keyout', keyFile, '-out', certFile], { stdio: 'ignore', windowsHide: true });
  const [key, cert] = await Promise.all([fs.readFile(keyFile), fs.readFile(certFile)]);
  const pin = `sha256:${createHash('sha256').update(new X509Certificate(cert).raw).digest('hex')}`;
  const ticket = { request_id: 'fixture', secret: 'wait-secret', match_code: '0123', expires_at_ms: Date.now() + 300_000 };
  const received = [];
  let createStatus = 404;
  let waitStatus = 200;
  let waits = 0;
  const server = https.createServer({ key, cert }, async (req, res) => {
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    received.push(JSON.parse(Buffer.concat(chunks)));
    if (req.url === '/v1/pair/requests') {
      res.writeHead(createStatus).end(JSON.stringify(ticket));
    } else if (req.url === '/v1/pair/requests/fixture/wait') {
      const response = ++waits === 1 ? { state: 'pending' } : {
        state: 'approved', hub_id: 'fixture-hub', device_id: 'device', role: 'limited', token: 'device-token',
      };
      res.writeHead(waitStatus).end(JSON.stringify(response));
    } else {
      res.writeHead(404).end();
    }
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => server.close());
  const address = `https://127.0.0.1:${server.address().port}`;
  const links = [];
  const saved = [];
  let storageBusy = true;
  const daemon = {
    status: { hubId: 'fixture-hub', machineId: 'machine', ipcReachable: true },
    requestPairing: async () => ({ hub_url: address, pin, ticket }),
    pairingQR: async (value) => { links.push(new URL(value)); return 'test-qr'; },
  };
  const signIn = new SignIn(daemon, async (space) => {
    if (storageBusy) throw new Error('fixture storage failure');
    saved.push(space);
  }, () => false, async () => {});
  const context = {};
  await assert.rejects(signIn.start(context, { address, pin: 'sha256:' + '0'.repeat(64) }), /证书/);
  assert.equal(received.length, 0);
  assert.equal(await signIn.start(context, { address, pin }), null);
  createStatus = 405;
  assert.equal(await signIn.start(context, { address, pin }), null);
  createStatus = 201;
  const display = await signIn.start(context, { address, pin });
  assert.deepEqual(display, { id: 'fixture', code: '0123', qr: 'test-qr', expiresAt: ticket.expires_at_ms });
  assert.deepEqual([...links[0].searchParams], [['hub', address], ['req', 'fixture'], ['code', '0123'], ['pin', pin]]);
  assert.equal(received[2].platform, 'desktop');
  assert.notEqual(received[2].name, '');
  assert.equal(signIn.wait({}, display.id), 'expired');
  const wait = signIn.wait(context, display.id);
  assert.equal(signIn.wait(context, display.id), wait);
  await assert.rejects(wait, /storage failure/);
  storageBusy = false;
  assert.equal(await signIn.wait(context, display.id), 'approved');
  assert.deepEqual(received.slice(3), [{ secret: 'wait-secret' }, { secret: 'wait-secret' }]);
  assert.deepEqual(saved.map(({ id, token, role }) => ({ id, token, role })), [{ id: 'fixture-hub', token: 'device-token', role: 'limited' }]);
  assert.equal(signIn.wait(context, display.id), 'expired');

  waitStatus = 404;
  const local = await signIn.start(context, null);
  assert.deepEqual(local, display);
  assert.equal(links[1].href, links[0].href);
  assert.equal(await signIn.wait(context, local.id), 'expired');
  assert.equal(saved.length, 1);
});

test('sign-in reports the hub\'s OS names', () => {
  const { hubOS } = require('../src/sign-in.cjs');
  assert.equal(hubOS('win32'), 'windows');
  assert.equal(hubOS('darwin'), 'darwin');
});
