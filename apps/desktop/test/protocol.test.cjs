const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const { createHash, X509Certificate } = require('node:crypto');
const { once } = require('node:events');
const fs = require('node:fs/promises');
const https = require('node:https');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const { verifiedAgent } = require('../src/network.cjs');
const { serveUI } = require('../src/protocol.cjs');

const upload = 'bonfire-app://ui/v1/uploads';
const session = '?session=my-mac/native/claude:fixture&name=hello.txt';
const maxUpload = 500 * 1024 * 1024;
const respond = (res, status, body) => res.writeHead(status, { 'Content-Type': 'application/json' }).end(body);

function post(resource, body, headers) {
  return new Request(resource, { method: 'POST', body, headers, duplex: 'half' });
}

test('rejects upload methods, paths and query parameters outside the allowlist', async () => {
  const context = { record: {}, uploadController: new AbortController() };
  let authenticated = false;
  const serve = serveUI('', context, () => { authenticated = true; });
  for (const req of [
    new Request(upload + session),
    new Request(upload + session, { method: 'PUT', body: 'fixture' }),
    post('bonfire-app://other/v1/uploads' + session, 'fixture'),
    post(upload + '/extra' + session, 'fixture'),
    post(upload, 'fixture'),
    post(upload + '?name=hello.txt', 'fixture'),
    post(upload + '?session=&name=hello.txt', 'fixture'),
    post(upload + session + '&env=my-mac/native', 'fixture'),
    post(upload + session + '&session=another', 'fixture'),
    post(upload + session + '&name=another.txt', 'fixture'),
    post(upload + session + '&token=fixture', 'fixture'),
    post(upload + session + '&extra=', 'fixture'),
    post(upload + '?session=' + 's'.repeat(603), 'fixture'),
    post(upload + '?env=' + 'e'.repeat(402), 'fixture'),
    post(upload + '?env=my-mac/native&name=' + 'n'.repeat(1025), 'fixture'),
    post(upload + '?session=' + '%61'.repeat(500) + '&name=' + '%61'.repeat(900), 'fixture'),
  ]) {
    assert.equal((await serve(req)).status, 404, `${req.method} ${req.url.slice(0, 100)}`);
  }
  assert.equal(authenticated, false);
});

test('cancels the upload stream if HTTPS rejects a header before sending', async () => {
  const context = { record: { origin: 'https://hub.example.com' }, uploadController: new AbortController() };
  const serve = serveUI('', context, () => 'test-token');
  const cancelled = Promise.withResolvers();
  const stream = new ReadableStream({ cancel() { cancelled.resolve(); } });
  const reply = await serve(post(upload + session, stream, { 'Content-Type': 'text/\x01plain' }));
  assert.equal(reply.status, 502);
  await cancelled.promise;
});

test('forwards scoped uploads over the verified HTTP route', { timeout: 25_000 }, async (t) => {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), 'bonfire-upload-'));
  t.after(() => fs.rm(root, { recursive: true, force: true }));
  const keyFile = path.join(root, 'key.pem');
  const certFile = path.join(root, 'cert.pem');
  execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-subj', '/CN=localhost',
    '-days', '1', '-keyout', keyFile, '-out', certFile], { stdio: 'ignore', windowsHide: true });
  const [key, cert] = await Promise.all([fs.readFile(keyFile), fs.readFile(certFile)]);
  const server = https.createServer({ key, cert });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { server.close(); server.closeAllConnections(); });
  const record = { origin: `https://127.0.0.1:${server.address().port}` };
  const pin = `sha256:${createHash('sha256').update(new X509Certificate(cert).raw).digest('hex')}`;
  const agent = verifiedAgent(pin);
  t.after(() => agent.destroy());
  const context = { record, directAgent: agent };
  const serve = serveUI('', context, (target) => {
    assert.equal(target, record);
    return 'test-token';
  });

  await t.test('streams before EOF, forwards a sane length and preserves a 201 response', async () => {
    context.uploadController = new AbortController();
    // Only the welcomed wire's agent has the right pin.
    context.wire = { welcomed: true, agent };
    context.directAgent = undefined;
    const first = Buffer.from('hello ');
    const last = Buffer.from('world');
    const body = '{"blob_id":"fixture","name":"hello.txt","mime":"text/plain","size":11}\n';
    let source;
    const stream = new ReadableStream({ start(controller) { source = controller; } });
    source.enqueue(first);
    const incoming = once(server, 'request');
    const pending = serve(post(upload + session, stream, {
      'Content-Type': 'text/plain', 'Content-Length': '11', Authorization: 'ignored', Range: 'bytes=0-5',
    }));
    const [req, res] = await incoming;
    assert.equal(req.method, 'POST');
    assert.equal(req.url, '/v1/uploads?session=my-mac%2Fnative%2Fclaude%3Afixture&name=hello.txt');
    assert.equal(req.headers.authorization, 'Bonfire test-token');
    assert.equal(req.headers['content-type'], 'text/plain');
    assert.equal(req.headers['content-length'], '11');
    assert.equal(req.headers.range, undefined);
    assert.deepEqual((await once(req, 'data'))[0], first);
    const end = once(req, 'end');
    const chunks = [];
    req.on('data', (chunk) => chunks.push(chunk));
    source.enqueue(last);
    source.close();
    await end;
    assert.deepEqual(Buffer.concat(chunks), last);
    respond(res, 201, body);
    const reply = await pending;
    assert.equal(reply.status, 201);
    assert.equal(reply.headers.get('content-type'), 'application/json');
    assert.equal(reply.headers.get('cache-control'), 'no-store');
    assert.equal(reply.headers.get('x-content-type-options'), 'nosniff');
    assert.equal(await reply.text(), body);
  });

  await t.test('uses chunked transfer with an unusable length and preserves hub errors', async () => {
    context.wire = null;
    context.directAgent = agent;
    const incoming = once(server, 'request');
    const pending = serve(post(upload + '?env=my-mac/native', 'fixture', {
      'Content-Type': 'a'.repeat(257), 'Content-Length': 'invalid',
    }));
    const [req, res] = await incoming;
    assert.equal(req.url, '/v1/uploads?env=my-mac%2Fnative');
    assert.equal(req.headers['content-length'], undefined);
    assert.equal(req.headers['transfer-encoding'], 'chunked');
    assert.equal(req.headers['content-type'], undefined);
    req.resume();
    await once(req, 'end');
    const body = '{"error":"the environment is offline"}';
    respond(res, 503, body);
    const reply = await pending;
    assert.equal(reply.status, 503);
    assert.equal(await reply.text(), body);
  });

  await t.test('cancels the remaining request body after an early hub error', async () => {
    const chunk = Buffer.from('fixture');
    const incoming = once(server, 'request');
    const stream = new ReadableStream({
      start(source) { source.enqueue(chunk); },
      cancel() { cancelled = true; },
    });
    let cancelled = false;
    const pending = serve(post(upload + session, stream));
    const [req, res] = await incoming;
    req.resume();
    const body = '{"error":"no such session"}';
    respond(res, 404, body);
    const reply = await pending;
    assert.equal(reply.status, 404);
    assert.equal(await reply.text(), body);
    assert.equal(cancelled, true);
  });

  await t.test('rejects a declared upload above the cap without opening an HTTP request', async () => {
    const reply = await serve(post(upload + session, 'fixture', { 'Content-Length': String(maxUpload + 1) }));
    assert.equal(reply.status, 413);
  });

  await t.test('aborts an open HTTP request if the streamed bytes exceed the cap', async () => {
    const chunk = Buffer.alloc(4 * 1024 * 1024);
    let cancelled = false;
    const stream = new ReadableStream({
      pull(source) { source.enqueue(chunk); },
      cancel() { cancelled = true; },
    });
    const incoming = once(server, 'request');
    const pending = serve(post(upload + session, stream, { 'Content-Type': 'video/mp4' }));
    const [req] = await incoming;
    let received = 0;
    req.on('data', (data) => { received += data.length; });
    const closed = new Promise((resolve) => req.once('close', resolve));
    const reply = await pending;
    assert.equal(reply.status, 413);
    await closed;
    assert.equal(req.complete, false);
    assert.ok(received > 0 && received <= maxUpload, received);
    assert.equal(cancelled, true);
  });

  await t.test('rejects an understated content length before forwarding extra bytes', async () => {
    const reply = await serve(post(upload + session, 'fixture', { 'Content-Length': '1' }));
    assert.equal(reply.status, 400);
  });

  await t.test('allows the hub up to ten idle minutes only on the upload route', async (t) => {
    const send = https.request;
    const idleTimeouts = [];
    t.mock.method(https, 'request', (...args) => {
      const outgoing = send(...args);
      idleTimeouts.push(t.mock.method(outgoing, 'setTimeout'));
      return outgoing;
    });
    const handle = (req, res) => {
      req.resume();
      req.once('end', () => respond(res, req.method === 'POST' ? 201 : 200, '{}'));
    };
    server.on('request', handle);
    t.after(() => server.off('request', handle));

    const uploaded = await serve(post(upload + session, 'fixture'));
    const avatar = await serve(new Request('bonfire-app://ui/v1/personas/fire_keeper'));
    assert.equal(uploaded.status, 201);
    assert.equal(avatar.status, 200);
    await avatar.text();
    assert.deepEqual(idleTimeouts.map((spy) => spy.mock.calls[0].arguments[0]), [600_000, 45_000]);
  });

  await t.test('aborts a running upload when its scope ends and refuses a retired context', async () => {
    let cancelled = false;
    const stream = new ReadableStream({
      start(source) { source.enqueue(Buffer.from('fixture')); },
      cancel() { cancelled = true; },
    });
    const incoming = once(server, 'request');
    const pending = serve(post(upload + session, stream));
    const [req] = await incoming;
    req.resume();
    const closed = new Promise((resolve) => req.once('close', resolve));
    context.uploadController.abort();
    assert.equal((await pending).status, 404);
    await closed;
    assert.equal(req.complete, false);
    assert.equal(cancelled, true);
    context.uploadController = new AbortController();
    context.retired = true;
    assert.equal((await serve(post(upload + session, 'fixture'))).status, 404);
  });
});
