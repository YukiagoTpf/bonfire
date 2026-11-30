const { hostname } = require('node:os');
const { pairTarget, pairPost, pairedSpace } = require('./network.cjs');

const newRequest = '/v1/pair/requests';
const rateLimited = '申请太频繁，请稍后再试';
// The hub takes Go's names (docs/protocol.md §9.8), not Node's win32.
const hubOS = (platform = process.platform) => (platform === 'win32' ? 'windows' : platform);
const deviceName = () => `${Array.from(hostname().trim()).slice(0, 28).join('') || 'Bonfire'} desktop`;

function readTicket(ticket) {
  if (typeof ticket?.request_id !== 'string' || !/^[A-Za-z0-9_-]{1,128}$/.test(ticket.request_id) ||
      typeof ticket.secret !== 'string' || !/^[A-Za-z0-9_-]{1,256}$/.test(ticket.secret) ||
      typeof ticket.match_code !== 'string' || !/^[0-9]{4}$/.test(ticket.match_code) ||
      !Number.isSafeInteger(ticket.expires_at_ms) || ticket.expires_at_ms <= 0) {
    throw new Error('Firelink 返回了无效的登录请求');
  }
  return ticket;
}

function approvalLink(target, ticket) {
  const query = new URLSearchParams({ hub: target.origin, req: ticket.request_id, code: ticket.match_code });
  if (target.pin) query.set('pin', target.pin);
  return `bonfire://approve?${query}`;
}

async function post(target, resource, input, options) {
  try {
    return await pairPost(target, resource, input, options);
  } catch (error) {
    if (options.signal.aborted) throw error;
    if (/CERT|SELF_SIGNED|UNABLE_TO_VERIFY/.test(error.code ?? '') || error.message === 'Firelink 证书指纹不匹配') {
      throw new Error('无法验证 Firelink 证书，请核对地址和证书指纹');
    }
    throw new Error('无法连接 Firelink，请检查网络和地址');
  }
}

class SignIn {
  constructor(daemon, save, hasSpace, checkStorage) {
    this.daemon = daemon;
    this.save = save;
    this.hasSpace = hasSpace;
    this.checkStorage = checkStorage;
    this.active = null;
  }

  cancel(context) {
    if (context && this.active?.context !== context) return;
    this.active?.controller.abort();
    this.active = null;
  }

  async start(context, input) {
    this.cancel();
    const controller = new AbortController();
    const entry = { context, controller };
    this.active = entry;
    let ready = false;
    try {
      const name = deviceName();
      const { signal } = controller;
      await this.checkStorage();
      signal.throwIfAborted();
      if (input === null) {
        const { hubId, machineId, ipcReachable } = this.daemon.status;
        if (!hubId || !machineId || this.hasSpace(hubId)) return null;
        if (!ipcReachable) throw new Error('本机 daemon 未连接，请启动后重新申请');
        let response;
        try { response = await this.daemon.requestPairing(name, signal); }
        catch { throw new Error('无法联系本机 daemon，请重新申请'); }
        if (response.error === 'unsupported' || (!response.ticket && !response.error)) return null;
        if (response.error === 'rate_limited') throw new Error(rateLimited);
        if (response.error) throw new Error('本机 daemon 未连上 Firelink，请重新申请');
        entry.target = pairTarget({ address: response.hub_url, pin: response.pin ?? '' });
        entry.ticket = readTicket(response.ticket);
        entry.hubId = hubId;
      } else {
        entry.target = pairTarget(input);
        const { status, reply } = await post(entry.target, newRequest, { name, platform: 'desktop', os: hubOS() },
          { status: 201, timeout: 15_000, signal });
        // A legacy hub serving the web UI only matches this path with its GET catch-all.
        if (status === 404 || status === 405) return null;
        if (status === 429) throw new Error(rateLimited);
        if (status !== 201) throw new Error('Firelink 未接受登录请求，请重新申请');
        entry.ticket = readTicket(reply);
      }
      signal.throwIfAborted();
      let qr;
      try { qr = await this.daemon.pairingQR(approvalLink(entry.target, entry.ticket)); }
      catch { throw new Error('无法生成登录二维码，请重新申请'); }
      signal.throwIfAborted();
      ready = true;
      return { id: entry.ticket.request_id, code: entry.ticket.match_code, qr, expiresAt: entry.ticket.expires_at_ms };
    } finally {
      if (this.active === entry && !ready) this.cancel(context);
    }
  }

  wait(context, id) {
    const entry = this.active;
    if (!entry || entry.context !== context || !entry.ticket || id !== entry.ticket.request_id) return 'expired';
    entry.waiting ??= this.finish(entry).finally(() => { entry.waiting = null; });
    return entry.waiting;
  }

  async finish(entry) {
    const { signal } = entry.controller;
    const resource = `${newRequest}/${entry.ticket.request_id}/wait`;
    while (!entry.approved) {
      const { status, reply } = await post(entry.target, resource, { secret: entry.ticket.secret },
        { status: 200, timeout: 35_000, signal });
      signal.throwIfAborted();
      if (status === 404 || reply?.state === 'denied') {
        if (this.active === entry) this.cancel(entry.context);
        return status === 404 ? 'expired' : 'denied';
      }
      if (status === 429) throw new Error(rateLimited);
      if (status !== 200) throw new Error('无法读取批准结果，请重新申请');
      if (reply?.state === 'pending') continue;
      if (reply?.state !== 'approved') throw new Error('Firelink 返回了无效的批准结果');
      const space = pairedSpace(entry.target, reply);
      if (entry.hubId && entry.hubId !== space.id) throw new Error('Firelink 与本机 daemon 的配对不一致');
      entry.approved = space;
    }
    signal.throwIfAborted();
    await this.save(entry.approved, entry.context);
    if (this.active === entry) this.cancel(entry.context);
    return 'approved';
  }
}

module.exports = { SignIn, approvalLink, hubOS };
