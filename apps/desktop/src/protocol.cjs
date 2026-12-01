const fs = require('node:fs/promises');
const path = require('node:path');
const { Readable, Transform } = require('node:stream');
const { request } = require('./network.cjs');

const origin = 'bonfire-app://ui';
const page = `${origin}/desktop.html`;
const csp = [
  "default-src 'self'", "script-src 'self'", "style-src 'self' 'unsafe-inline'",
  "img-src 'self' data: blob:", "media-src 'self' blob:", "connect-src 'self'",
  "object-src 'none'", "base-uri 'none'", "form-action 'none'", "frame-ancestors 'none'",
  "frame-src 'none'", "worker-src 'none'",
].join('; ');
const mime = new Map([
  ['.html', 'text/html; charset=utf-8'], ['.js', 'text/javascript; charset=utf-8'],
  ['.css', 'text/css; charset=utf-8'], ['.woff2', 'font/woff2'], ['.png', 'image/png'],
  ['.svg', 'image/svg+xml'], ['.ico', 'image/x-icon'], ['.webp', 'image/webp'],
]);
const passive = new Set(['image/png', 'image/jpeg', 'image/jpg', 'image/gif', 'image/webp',
  'image/bmp', 'image/avif', 'video/mp4', 'video/webm', 'video/quicktime', 'video/ogg']);
const uploadPath = '/v1/uploads';
const maxUpload = 500 * 1024 * 1024;
const maxUploadReply = 64 * 1024;
// Firelink replies after the destination machine receives the complete file.
const uploadIdleTimeoutMs = 10 * 60_000;
// Hub IDs are up to 200 bytes. Session and environment keys also count their slashes.
const uploadQueryLimits = new Map([['session', 602], ['env', 401], ['name', 1024]]);
const uploadHeaders = {
  'Content-Type': 'application/json',
  'Cache-Control': 'no-store',
  'Content-Security-Policy': "sandbox; default-src 'none'",
  'X-Content-Type-Options': 'nosniff',
};

function mediaOperation(url, method) {
  if (url.pathname === uploadPath) {
    if (method !== 'POST' || url.hash || url.search.length > 4096) return false;
    const seen = new Set();
    for (const [key, value] of url.searchParams) {
      const limit = uploadQueryLimits.get(key);
      if (!limit || seen.has(key) || Buffer.byteLength(value) > limit || (key !== 'name' && !value)) return false;
      seen.add(key);
    }
    return seen.has('session') !== seen.has('env');
  }
  if (url.search.length > 2048) return false;
  if (/^\/v1\/blobs\/[0-9a-f]{32}$/.test(url.pathname)) return method === 'GET' || method === 'HEAD';
  return url.pathname === '/v1/personas/fire_keeper' && ['GET', 'HEAD', 'PUT', 'DELETE'].includes(method);
}

function requestMedia(req, context, resource, { headers, body, signal = req.signal, idleTimeoutMs }) {
  const agent = context.wire?.welcomed ? context.wire.agent : context.directAgent;
  return request(context.record.origin, resource, { agent, method: req.method, headers, body, signal, idleTimeoutMs });
}

async function media(req, url, context, tokenFor) {
  if (context.retired || !context.record) return new Response(null, { status: 404 });
  const { record } = context;
  const headers = { Authorization: `Bonfire ${await tokenFor(record)}` };
  for (const key of ['range', 'if-none-match', 'if-range', 'content-type']) {
    const value = req.headers.get(key);
    if (value && value.length <= 256) headers[key] = value;
  }
  let body;
  if (req.method === 'PUT') {
    const maxAvatar = 512 * 1024;
    const reader = req.body?.getReader();
    if (!reader) return new Response(null, { status: 400 });
    const chunks = [];
    let size = 0;
    try {
      for (;;) {
        const part = await reader.read();
        if (part.done) break;
        size += part.value.byteLength;
        if (size > maxAvatar) {
          await reader.cancel();
          return new Response(null, { status: 413 });
        }
        chunks.push(part.value);
      }
    } finally {
      reader.releaseLock();
    }
    body = Buffer.concat(chunks);
    headers['Content-Length'] = body.length;
  }
  if (context.retired) return new Response(null, { status: 404 });
  const res = await requestMedia(req, context, url.pathname + url.search, { headers, body });
  const maxMedia = 512 * 1024 * 1024;
  if (Number(res.headers['content-length']) > maxMedia || context.retired) {
    res.destroy();
    return new Response(null, { status: 413 });
  }
  const out = new Headers({
    'Cache-Control': 'no-store',
    'Content-Security-Policy': "sandbox; default-src 'none'",
    'X-Content-Type-Options': 'nosniff',
  });
  for (const key of ['accept-ranges', 'content-range', 'content-length', 'etag', 'last-modified']) {
    const value = res.headers[key];
    if (typeof value === 'string') out.set(key, value);
  }
  const rawType = (res.headers['content-type'] ?? '').split(';')[0].toLowerCase();
  if (passive.has(rawType) || res.statusCode >= 400 || req.method === 'PUT') {
    out.set('Content-Type', passive.has(rawType) ? rawType : 'application/json');
  } else {
    out.set('Content-Type', 'application/octet-stream');
    out.set('Content-Disposition', 'attachment');
  }
  if (req.method === 'HEAD' || [204, 205, 304].includes(res.statusCode)) {
    res.resume();
    return new Response(null, { status: res.statusCode, headers: out });
  }
  let total = 0;
  const bounded = new Transform({
    transform(chunk, _encoding, done) {
      total += chunk.length;
      if (total > maxMedia || context.retired) done(new Error('resource closed'));
      else done(null, chunk);
    },
  });
  bounded.on('close', () => { if (!res.complete) res.destroy(); });
  res.on('error', (error) => bounded.destroy(error));
  res.pipe(bounded);
  return new Response(Readable.toWeb(bounded), { status: res.statusCode, headers: out });
}

function uploadError(status, error) {
  return Response.json({ error }, { status, headers: uploadHeaders });
}

async function upload(req, url, context, tokenFor) {
  const scope = context.uploadController?.signal;
  const unavailable = () => context.retired || !context.record || !scope || scope.aborted;
  const closed = () => uploadError(404, 'the upload space is no longer available');
  const controller = new AbortController();
  let body;
  let bodyError;
  let reply;
  try {
    if (unavailable()) return closed();
    const rawLength = req.headers.get('content-length');
    const length = rawLength && /^\d+$/.test(rawLength) ? Number(rawLength) : undefined;
    if (length > maxUpload) return uploadError(413, 'the file is larger than 500 MB');
    if (!req.body && length > 0) return uploadError(400, 'upload content length does not match the body');

    const headers = { Authorization: `Bonfire ${await tokenFor(context.record)}` };
    if (unavailable()) return closed();
    const contentType = req.headers.get('content-type');
    if (contentType && contentType.length <= 256) headers['Content-Type'] = contentType;
    if (length !== undefined) headers['Content-Length'] = length;

    const signal = AbortSignal.any([req.signal, scope, controller.signal]);
    if (req.body) {
      let size = 0;
      const rejectBody = (status, message) => {
        bodyError = uploadError(status, message);
        throw new Error(message);
      };
      const bounded = new TransformStream({
        transform(chunk, output) {
          size += chunk.byteLength;
          if (size > maxUpload) rejectBody(413, 'the file is larger than 500 MB');
          if (length !== undefined && size > length) rejectBody(400, 'upload content length does not match the body');
          output.enqueue(chunk);
        },
        flush() {
          if (length !== undefined && size !== length) rejectBody(400, 'upload content length does not match the body');
        },
      });
      body = Readable.fromWeb(req.body.pipeThrough(bounded), { signal });
    }
    const res = await requestMedia(req, context, `${uploadPath}?${url.searchParams}`, {
      headers, body, signal, idleTimeoutMs: uploadIdleTimeoutMs,
    });
    const chunks = [];
    let size = 0;
    for await (const chunk of res) {
      size += chunk.length;
      if (size > maxUploadReply) throw new Error('Firelink upload response too large');
      chunks.push(chunk);
    }
    reply = new Response(size ? Buffer.concat(chunks) : null, { status: res.statusCode, headers: uploadHeaders });
  } catch {
    reply = uploadError(502, 'the upload request failed');
  } finally {
    // An early hub error can arrive before the renderer finishes sending.
    if (body && !body.readableEnded) controller.abort();
    if (req.body && !req.body.locked && !req.bodyUsed) void req.body.cancel().catch(() => {});
  }
  return unavailable() ? closed() : bodyError ?? reply;
}

function serveUI(root, context, tokenFor) {
  return async (req) => {
    try {
      const url = new URL(req.url);
      if (url.protocol !== 'bonfire-app:' || url.host !== 'ui' || url.username || url.password) {
        return new Response(null, { status: 404 });
      }
      if (url.pathname.startsWith('/v1/')) {
        if (!mediaOperation(url, req.method)) return new Response(null, { status: 404 });
        if (url.pathname === uploadPath) return await upload(req, url, context, tokenFor);
        return await media(req, url, context, tokenFor);
      }
      if (req.method !== 'GET') return new Response(null, { status: 405 });
      const source = url.pathname === '/desktop.html'
        ? 'desktop.html'
        : /^\/assets\/[A-Za-z0-9_-]+\.[a-z0-9]+$/.test(url.pathname) ? url.pathname.slice(1) : '';
      const format = mime.get(path.extname(source));
      if (!format) return new Response(null, { status: 404 });
      return new Response(await fs.readFile(path.join(root, source)), {
        headers: { 'Content-Type': format, 'Content-Security-Policy': csp, 'X-Content-Type-Options': 'nosniff' },
      });
    } catch {
      return new Response(null, { status: 502 });
    }
  };
}

module.exports = { mediaOperation, page, serveUI };
