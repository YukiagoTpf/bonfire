const { execFile } = require('node:child_process');
const { promisify } = require('node:util');
const runFile = promisify(execFile);

const unknown = { state: 'unknown', installed: false, running: false, ipcReachable: false, finding: 'cli_unavailable' };
const count = (value) => Number.isSafeInteger(value) && value >= 0 && value <= 100_000;
const id = (value) => typeof value === 'string' && /^[A-Za-z0-9_-]{1,128}$/.test(value) ? value : '';

function parseStatus(raw) {
  if (!raw || !['running', 'stopped', 'missing', 'unknown'].includes(raw.state) ||
      typeof raw.installed !== 'boolean' || typeof raw.service_running !== 'boolean' ||
      typeof raw.ipc_reachable !== 'boolean' || typeof raw.bonfire_home !== 'string' ||
      typeof raw.version !== 'string' || !Number.isSafeInteger(raw.build) || raw.build < 0) return unknown;
  const agents = raw.agents && count(raw.agents.working) && count(raw.agents.waiting)
    ? { working: raw.agents.working, waiting: raw.agents.waiting } : undefined;
  return { state: raw.state, installed: raw.installed, running: raw.service_running, ipcReachable: raw.ipc_reachable,
    finding: typeof raw.finding === 'string' ? raw.finding : '', version: raw.version.slice(0, 128), build: raw.build,
    hubId: id(raw.hub_id), machineId: id(raw.machine_id),
    hubURL: typeof raw.hub_url === 'string' && raw.hub_url.length <= 2048 ? raw.hub_url : '',
    pin: typeof raw.pin === 'string' && /^sha256:[0-9a-f]{64}$/i.test(raw.pin) ? raw.pin : '',
    agents };
}

function allowedAction(status) {
  if (status.running || status.ipcReachable || status.finding) return null;
  if (status.state === 'missing' && !status.installed) return 'install';
  if (status.state === 'stopped' && status.installed && status.version) return 'start';
  return null;
}

function defaultSpace(view, status) {
  return status.machineId && view.spaces.some((space) => space.id === status.hubId) ? status.hubId : view.active;
}

class LocalDaemon {
  constructor(executable, changed) {
    this.executable = executable;
    this.changed = changed;
    this.status = unknown;
    this.busy = false;
    this.reading = null;
  }

  view() {
    const { hubURL: _hubURL, pin: _pin, ...status } = this.status;
    return { ...status, busy: this.busy, action: this.busy ? null : allowedAction(this.status) };
  }

  refresh() {
    if (this.reading) return this.reading;
    this.reading = this.read().finally(() => { this.reading = null; });
    return this.reading;
  }

  async read() {
    let next = unknown;
    try {
      const { stdout } = await this.run(['status', '--json'], 6_000);
      next = parseStatus(JSON.parse(stdout));
    } catch {}
    if (JSON.stringify(this.status) !== JSON.stringify(next)) {
      this.status = next;
      this.changed();
    }
  }

  async perform(action) {
    if (this.busy || !['install', 'start'].includes(action)) throw new Error('本机服务操作不可用');
    this.busy = true;
    this.changed();
    try {
      await this.refresh();
      if (action !== allowedAction(this.status)) throw new Error('本机状态已变化');
      await this.run(action === 'install' ? ['install', '--fresh'] : ['start-daemon'], 50_000);
    } finally {
      await this.refresh();
      this.busy = false;
      this.changed();
    }
  }

  run(args, timeout) {
    return runFile(this.executable, args, { timeout, windowsHide: true, encoding: 'utf8', maxBuffer: 64 * 1024 });
  }

  async requestPairing(name, signal) {
    const { stdout } = await runFile(this.executable, ['desktop-pairing', 'request', name], {
      timeout: 10_000, signal, windowsHide: true, encoding: 'utf8', maxBuffer: 64 * 1024,
    });
    return JSON.parse(stdout);
  }

  async pairingQR(link) {
    const { stdout } = await this.run(['desktop-pairing', 'qr', link], 5_000);
    return `data:image/png;base64,${stdout.trim()}`;
  }
}

module.exports = { LocalDaemon, allowedAction, defaultSpace, parseStatus };
