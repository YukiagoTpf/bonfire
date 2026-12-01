const https = require('node:https');
const tls = require('node:tls');
const { createHash, timingSafeEqual } = require('node:crypto');
const { isIP } = require('node:net');
const { Readable } = require('node:stream');
const WebSocket = require('ws');

const maxFrame = 2 * 1024 * 1024;
const tlsTimeout = 10_000;

function tlsHost(url) {
  return url.hostname.replace(/^\[|\]$/g, '');
}

function trustedRoots() {
  const roots = tls.getCACertificates;
  return roots && [...new Set([...roots('default'), ...roots('system')])];
}

function fingerprint(pin) {
  if (!pin) return null;
  if (!/^sha256:[0-9a-f]{64}$/.test(pin)) throw new Error('证书指纹格式无效');
  return Buffer.from(pin.slice(7), 'hex');
}

function verifiedTLS(options, expected, hostname, complete) {
  const socket = tls.connect({ ...options, rejectUnauthorized: !expected });
  const timeout = setTimeout(() => socket.destroy(new Error('TLS handshake timed out')), tlsTimeout);
  const closed = () => failed(new Error('TLS connection closed before verification'));
  const failed = (error) => {
    clearTimeout(timeout);
    socket.removeListener('close', closed);
    socket.destroy();
    complete(error);
  };
  socket.once('error', failed);
  socket.once('close', closed);
  socket.once('secureConnect', () => {
    clearTimeout(timeout);
    socket.removeListener('error', failed);
    socket.removeListener('close', closed);
    if (expected) {
      const cert = socket.getPeerCertificate();
      if (!cert.raw || !timingSafeEqual(createHash('sha256').update(cert.raw).digest(), expected)) {
        failed(new Error('Firelink 证书指纹不匹配'));
        return;
      }
      const mismatch = hostname && tls.checkServerIdentity(hostname, cert);
      if (mismatch) {
        failed(mismatch);
        return;
      }
    }
    complete(null, socket);
  });
  return socket;
}

function pairTarget(input) {
  if (!input || typeof input.address !== 'string' || input.address.length > 2048 ||
      typeof input.pin !== 'string') {
    throw new Error('配对资料无效');
  }
  const address = input.address.trim();
  let url;
  try { url = new URL(address.includes('://') ? address : `https://${address}`); }
  catch { throw new Error('请输入 Firelink 的 HTTPS 地址'); }
  if (url.protocol !== 'https:' || url.username || url.password || url.pathname !== '/' || url.search || url.hash) {
    throw new Error('请输入 Firelink 的 HTTPS 地址');
  }
  const pin = input.pin.trim().toLowerCase();
  if (pin && !/^sha256:[0-9a-f]{64}$/.test(pin)) throw new Error('证书指纹格式无效');
  return { origin: url.origin, pin };
}

function pairDetails(input) {
  const target = pairTarget(input);
  const code = typeof input.code === 'string' ? input.code.trim() : '';
  if (!code || code.length > 256) throw new Error('请输入有效的设备配对码');
  return { ...target, code };
}

function verifiedAgent(pin, hostname) {
  const expected = fingerprint(pin);
  if (!expected) return new https.Agent({ keepAlive: true, maxSockets: 12, ca: trustedRoots(), rejectUnauthorized: true });
  const agent = new https.Agent({ keepAlive: true, maxSockets: 12, maxCachedSessions: 0 });
  // Give the HTTP agent its socket only after the pinned handshake succeeds.
  // Node's usual checkServerIdentity runs only after CA verification.
  agent.createConnection = (options, complete) => {
    verifiedTLS(options, expected, hostname, complete);
  };
  return agent;
}

function connectTunnel(proxy, agent, authority, authorization, signal) {
  const host = tlsHost(proxy);
  return new Promise((resolve, reject) => {
    const req = https.request(proxy, {
      agent, signal, method: 'CONNECT', path: authority,
      servername: isIP(host) ? '' : host, maxHeaderSize: 8 * 1024,
      headers: { Host: authority, 'Proxy-Authorization': authorization },
    });
    req.once('connect', (response, socket, head) => {
      if (response.statusCode !== 200 || head.length) {
        socket.destroy();
        reject(new Error('Firelink relay rejected CONNECT'));
        return;
      }
      resolve(socket);
    });
    req.once('error', reject);
    req.end();
  });
}

function relayAgent(space, offer, token) {
  const target = new URL(space.origin);
  const host = tlsHost(target);
  const authority = `${target.hostname}:${target.port || 443}`;
  const proxy = new URL(offer.proxy.origin);
  const expected = fingerprint(space.pin);
  const ca = expected ? undefined : trustedRoots();
  const proxyAgent = verifiedAgent(offer.proxy.pin, tlsHost(proxy));
  const authorization = 'Basic ' + Buffer.from(`${offer.proxy.deviceId}:${token}`).toString('base64');
  const controller = new AbortController();
  // The hub allows four tunnels per proxy device. WSS takes one; leave room for it.
  const agent = new https.Agent({ keepAlive: true, maxSockets: 3, maxCachedSessions: 0 });
  agent.createConnection = (_options, complete) => {
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(tlsTimeout)]);
    const dial = async () => {
      signal.throwIfAborted();
      if (!offer.eligible()) throw new Error('Firelink relay no longer available');
      const outer = await connectTunnel(proxy, proxyAgent, authority, authorization, signal);
      try {
        signal.throwIfAborted();
        if (!offer.eligible()) throw new Error('Firelink relay no longer available');
        const inner = await new Promise((resolve, reject) => {
          const inner = verifiedTLS({ socket: outer, host, servername: isIP(host) ? '' : host, ca }, expected, host,
            (error, socket) => {
              signal.removeEventListener('abort', cancel);
              if (error) reject(error);
              else resolve(socket);
            });
          const cancel = () => inner.destroy(signal.reason);
          signal.addEventListener('abort', cancel, { once: true });
        });
        if (signal.aborted || !offer.eligible()) {
          inner.destroy();
          throw new Error('Firelink relay no longer available');
        }
        return inner;
      } catch (error) {
        outer.destroy();
        throw error;
      }
    };
    void dial().then((socket) => complete(null, socket), complete);
  };
  const destroy = agent.destroy.bind(agent);
  agent.destroy = () => {
    controller.abort();
    proxyAgent.destroy();
    destroy();
  };
  return agent;
}

function request(origin, resource, { agent, method = 'GET', headers = {}, body, signal, idleTimeoutMs = 45_000 } = {}) {
  const target = new URL(resource, origin);
  if (target.origin !== origin || target.protocol !== 'https:') throw new Error('无效的 Firelink 请求');
  return new Promise((resolve, reject) => {
    const req = https.request(target, { agent, method, headers, signal }, (res) => {
      if (res.statusCode >= 300 && res.statusCode < 400 && res.statusCode !== 304) {
        res.destroy();
        reject(new Error('Firelink 重定向已拒绝'));
        return;
      }
      resolve(res);
    });
    req.setTimeout(idleTimeoutMs, () => req.destroy(new Error('Firelink 请求超时')));
    req.once('error', reject);
    if (body instanceof Readable) {
      body.once('error', (error) => req.destroy(error));
      req.once('close', () => body.destroy());
      body.pipe(req);
    } else req.end(body);
  });
}

async function pairPost(target, resource, input, { signal, timeout, status }) {
  const agent = verifiedAgent(target.pin);
  try {
    const data = JSON.stringify(input);
    const deadline = AbortSignal.timeout(timeout);
    const res = await request(target.origin, resource, {
      agent, method: 'POST', signal: signal ? AbortSignal.any([signal, deadline]) : deadline, body: data,
      headers: { 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(data) },
    });
    if (res.statusCode !== status) {
      res.destroy();
      return { status: res.statusCode };
    }
    const chunks = [];
    let size = 0;
    for await (const chunk of res) {
      size += chunk.length;
      if (size > 16 * 1024) throw new Error('Firelink 配对响应过大');
      chunks.push(chunk);
    }
    return { status, reply: JSON.parse(Buffer.concat(chunks)) };
  } finally {
    agent.destroy();
  }
}

function pairedSpace({ origin, pin }, reply) {
  if (typeof reply?.hub_id !== 'string' || !/^[A-Za-z0-9_-]{1,128}$/.test(reply.hub_id) ||
      typeof reply.device_id !== 'string' || !/^[A-Za-z0-9_-]{1,128}$/.test(reply.device_id) ||
      typeof reply.token !== 'string' || !/^[A-Za-z0-9_-]{1,256}$/.test(reply.token) ||
      !['owner', 'limited'].includes(reply.role)) {
    throw new Error('Firelink 返回了无效的设备凭据');
  }
  return {
    id: reply.hub_id, label: typeof reply.hub_name === 'string' ? reply.hub_name.slice(0, 128) : 'Firelink',
    deviceId: reply.device_id, role: reply.role, origin, pin, token: reply.token,
  };
}

async function redeem(input) {
  const target = pairDetails(input);
  const { status, reply } = await pairPost(target, '/v1/pair', { code: target.code, platform: 'desktop' }, { status: 200, timeout: 15_000 });
  if (status !== 200) throw new Error(status === 429 ? '配对请求太多，稍后再试' : '配对失败，请检查设备码');
  return pairedSpace(target, reply);
}

function clientSocket(space, agent, token) {
  const url = new URL('/v1/client', space.origin);
  url.protocol = 'wss:';
  return new WebSocket(url, {
    agent, headers: { Authorization: `Bonfire ${token}` },
    followRedirects: false, perMessageDeflate: false, maxPayload: maxFrame,
    handshakeTimeout: 15_000,
  });
}

function trySocket(space, token, route, signal, open) {
  if (signal.aborted) return Promise.resolve(1001);
  return new Promise((resolve) => {
    const socket = clientSocket(space, route.agent, token);
    const abort = () => socket.terminate();
    signal.addEventListener('abort', abort, { once: true });
    socket.on('error', () => {}); // The close code is what HubLink handles.
    socket.once('open', () => {
      open(socket, route);
      resolve(null);
    });
    socket.once('close', (code) => {
      signal.removeEventListener('abort', abort);
      resolve(code);
    });
  });
}

async function connectSpace(space, agent, token, { signal, relays, open }) {
  let code = await trySocket(space, token, { agent }, signal, open);
  if (code !== 1006 || signal.aborted) return code;
  for (const offer of relays()) {
    if (signal.aborted) break;
    let tunnel;
    try {
      const proxyToken = await offer.token();
      if (signal.aborted || !offer.eligible()) continue;
      tunnel = relayAgent(space, offer, proxyToken);
      code = await trySocket(space, token, { agent: tunnel, relay: offer.proxy, eligible: offer.eligible }, signal, open);
      if (code === null) return code;
    } catch {
      // A bad or retired proxy credential does not prevent trying the next offer.
    }
    tunnel?.destroy();
  }
  return code;
}

module.exports = { clientSocket, connectSpace, maxFrame, pairDetails, pairPost, pairedSpace, pairTarget, redeem, request, verifiedAgent };
