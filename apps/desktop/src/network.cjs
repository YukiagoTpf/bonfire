const https = require('node:https');
const tls = require('node:tls');
const { createHash, timingSafeEqual } = require('node:crypto');
const WebSocket = require('ws');

const maxFrame = 2 * 1024 * 1024;

function pairDetails(input) {
  if (!input || typeof input.address !== 'string' || input.address.length > 2048 ||
      typeof input.code !== 'string' || typeof input.pin !== 'string') {
    throw new Error('配对资料无效');
  }
  const address = input.address.trim();
  const url = new URL(address.includes('://') ? address : `https://${address}`);
  if (url.protocol !== 'https:' || url.username || url.password || url.pathname !== '/' || url.search || url.hash) {
    throw new Error('请输入 Firelink 的 HTTPS 地址');
  }
  const code = input.code.trim();
  const pin = input.pin.trim().toLowerCase();
  if (!code || code.length > 256) throw new Error('请输入有效的设备配对码');
  if (pin && !/^sha256:[0-9a-f]{64}$/.test(pin)) throw new Error('证书指纹格式无效');
  return { origin: url.origin, code, pin };
}

function verifiedAgent(pin) {
  if (!pin) {
    const roots = tls.getCACertificates;
    const ca = roots && [...new Set([...roots('default'), ...roots('system')])];
    return new https.Agent({ keepAlive: true, maxSockets: 12, ...(ca ? { ca } : {}) });
  }
  if (!/^sha256:[0-9a-f]{64}$/.test(pin)) throw new Error('证书指纹格式无效');
  const expected = Buffer.from(pin.slice(7), 'hex');
  const agent = new https.Agent({ keepAlive: true, maxSockets: 12, maxCachedSessions: 0 });
  // Give the HTTP agent its socket only after the pinned handshake succeeds.
  // Node's usual checkServerIdentity runs only after CA verification.
  agent.createConnection = (options, complete) => {
    const socket = tls.connect({ ...options, rejectUnauthorized: false });
    const failed = (error) => {
      socket.destroy();
      complete(error);
    };
    socket.once('error', failed);
    socket.setTimeout(10_000, () => socket.destroy(new Error('TLS handshake timed out')));
    socket.once('secureConnect', () => {
      socket.removeListener('error', failed);
      socket.setTimeout(0);
      const cert = socket.getPeerCertificate();
      if (!cert.raw || !timingSafeEqual(createHash('sha256').update(cert.raw).digest(), expected)) {
        failed(new Error('Firelink 证书指纹不匹配'));
        return;
      }
      complete(null, socket);
    });
    return undefined;
  };
  return agent;
}

function request(origin, resource, { agent, method = 'GET', headers = {}, body, signal } = {}) {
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
    req.setTimeout(45_000, () => req.destroy(new Error('Firelink 请求超时')));
    req.once('error', reject);
    req.end(body);
  });
}

async function redeem(input) {
  const { origin, code, pin } = pairDetails(input);
  const agent = verifiedAgent(pin);
  try {
    const data = JSON.stringify({ code, platform: 'desktop' });
    const res = await request(origin, '/v1/pair', {
      agent, method: 'POST', signal: AbortSignal.timeout(15_000), body: data,
      headers: { 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(data) },
    });
    if (res.statusCode !== 200) {
      res.destroy();
      throw new Error(res.statusCode === 429 ? '配对请求太多，稍后再试' : '配对失败，请检查设备码');
    }
    const chunks = [];
    let size = 0;
    for await (const chunk of res) {
      size += chunk.length;
      if (size > 16 * 1024) throw new Error('Firelink 配对响应过大');
      chunks.push(chunk);
    }
    const reply = JSON.parse(Buffer.concat(chunks));
    if (!/^[A-Za-z0-9_-]{1,128}$/.test(reply.hub_id ?? '') || typeof reply.hub_id !== 'string' ||
        typeof reply.device_id !== 'string' || !/^[A-Za-z0-9_-]{1,128}$/.test(reply.device_id) ||
        typeof reply.token !== 'string' || !/^[A-Za-z0-9_-]{1,256}$/.test(reply.token) ||
        !['owner', 'limited'].includes(reply.role)) {
      throw new Error('需要 Firelink 的设备配对码');
    }
    return {
      id: reply.hub_id, label: typeof reply.hub_name === 'string' ? reply.hub_name.slice(0, 128) : 'Firelink',
      deviceId: reply.device_id, role: reply.role, origin, pin, token: reply.token,
    };
  } finally {
    agent.destroy();
  }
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

module.exports = { clientSocket, maxFrame, pairDetails, redeem, request, verifiedAgent };
