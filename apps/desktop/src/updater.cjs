const { execFile, spawn } = require('node:child_process');
const { createHash, createPublicKey, verify } = require('node:crypto');
const { once } = require('node:events');
const { constants, createReadStream, createWriteStream } = require('node:fs');
const fs = require('node:fs/promises');
const path = require('node:path');
const { pipeline } = require('node:stream/promises');
const { promisify } = require('node:util');
const { request, verifiedAgent } = require('./network.cjs');
const { bonfireBuild, bonfireReleaseKeys } = require('../package.json');

// An extracted macOS bundle contains real .asar files. Electron's virtual
// filesystem treats those as directories during recursive removal.
const disk = process.versions.electron ? require('original-fs').promises : fs;
const runFile = promisify(execFile);
const firstCheck = 5_000;
const checkInterval = 6 * 60 * 60_000;
const nudgeInterval = 10 * 60_000;
const fleetInterval = 60_000;
const quitTimeout = 20_000;
const hiddenLifetime = 10 * 60_000;
const maxInstallLog = 256 * 1024;
const maxPackage = 512 * 1024 * 1024;
const maxMetadata = 128 * 1024;
const platforms = {
  'darwin-arm64': { name: 'desktop-darwin-arm64', file: 'desktop-darwin-arm64.zip' },
  'win32-x64': { name: 'desktop-windows-amd64', file: 'desktop-windows-amd64.exe' },
};
const bundleId = 'app.bonfire.desktop';

function sha256(bytes) {
  return createHash('sha256').update(bytes).digest('hex');
}

function parseSums(sums) {
  const files = new Map();
  for (const line of sums.toString('utf8').split('\n')) {
    if (!line.trim()) continue;
    const match = /^([0-9a-f]{64}) +(.+)$/i.exec(line.trim());
    const file = match?.[2].trim().replace(/^\*/, '');
    if (!file || file === '.' || file === '..' || /[/\\]/.test(file) || files.has(file)) {
      throw new Error('invalid SHA256SUMS');
    }
    files.set(file, match[1].toLowerCase());
  }
  return files;
}

function releaseKeys(value) {
  return (value ?? '').split(',').filter(Boolean).map((key) => {
    const bytes = Buffer.from(key, 'base64');
    if (bytes.length !== 32) throw new Error('invalid desktop release key');
    return createPublicKey({ key: { kty: 'OKP', crv: 'Ed25519', x: bytes.toString('base64url') }, format: 'jwk' });
  });
}

function verifyRelease(meta, platform, ownBuild, keys) {
  if (meta?.platform !== platform.name || !Number.isSafeInteger(meta.build) || meta.build <= 0) {
    throw new Error('invalid desktop update metadata');
  }
  if (meta.build <= ownBuild) return null;
  if (!Number.isSafeInteger(meta.size) || meta.size <= 0 || meta.size > maxPackage ||
      typeof meta.sha256 !== 'string' || !/^[a-f0-9]{64}$/.test(meta.sha256) ||
      ![meta.sums, meta.sums_sig, meta.dist_manifest].every((field) => typeof field === 'string' && field.length > 0)) {
    throw new Error('incomplete desktop release');
  }
  const sums = Buffer.from(meta.sums, 'base64');
  const signature = Buffer.from(meta.sums_sig, 'base64');
  if (signature.length !== 64 || !keys.some((key) => verify(null, sums, key, signature))) {
    throw new Error('invalid desktop release signature');
  }
  const files = parseSums(sums);
  const bytes = Buffer.from(meta.dist_manifest, 'base64');
  if (files.get(platform.file) !== meta.sha256 || files.get('dist.json') !== sha256(bytes)) {
    throw new Error('desktop release does not match signed SHA256SUMS');
  }
  const manifest = JSON.parse(bytes);
  if (manifest?.build !== meta.build || typeof manifest.desktop_version !== 'string' ||
      !manifest.desktop_version || manifest.desktop_version !== meta.version || manifest.commit !== meta.commit) {
    throw new Error('desktop release does not match signed dist.json');
  }
  return { build: meta.build, version: meta.version, size: meta.size, hash: meta.sha256 };
}

function updateSpace(spaces, daemonStatus) {
  return spaces.find(daemonStatus.hubId) ?? spaces.records[0];
}

async function getRelease(get, platform, ownBuild, keys) {
  const response = await get(`/v1/app/latest?platform=${platform.name}`, AbortSignal.timeout(30_000));
  if (response.statusCode === 404) {
    response.destroy();
    return null;
  }
  if (response.statusCode !== 200) {
    response.destroy();
    throw new Error(`Firelink latest returned ${response.statusCode}`);
  }
  const chunks = [];
  let size = 0;
  for await (const chunk of response) {
    size += chunk.length;
    if (size > maxMetadata) throw new Error('desktop release metadata is too large');
    chunks.push(chunk);
  }
  return verifyRelease(JSON.parse(Buffer.concat(chunks)), platform, ownBuild, keys);
}

async function download(get, platform, release, root, signal) {
  await fs.mkdir(root, { recursive: true, mode: 0o700 });
  const dir = await fs.mkdtemp(path.join(root, 'download-'));
  const file = path.join(dir, platform.file);
  try {
    const response = await get(`/v1/app/${platform.name}/${release.build}/package`, signal);
    if (response.statusCode !== 200) {
      response.destroy();
      throw new Error(`Firelink package returned ${response.statusCode}`);
    }
    let size = 0;
    const hash = createHash('sha256');
    await pipeline(response, async function* (source) {
      for await (const chunk of source) {
        size += chunk.length;
        if (size > release.size) throw new Error('desktop package exceeds its reported size');
        hash.update(chunk);
        yield chunk;
      }
    }, createWriteStream(file, { flags: 'wx', mode: 0o600 }), { signal });
    if (size !== release.size || hash.digest('hex') !== release.hash) {
      throw new Error('desktop package size or SHA-256 mismatch');
    }
    return { dir, file };
  } catch (error) {
    await remove(dir);
    throw error;
  }
}

async function installedPath(app) {
  const executable = await fs.realpath(app.getPath('exe'));
  const dir = path.dirname(executable);
  if (process.platform === 'win32') {
    // electron-builder names the uninstaller after win.executableName.
    if (path.basename(executable).toLowerCase() !== 'bonfiredesktop.exe' ||
        !(await fs.stat(path.join(dir, 'Uninstall BonfireDesktop.exe')).catch(() => null))?.isFile()) return null;
    // fs.access on Windows does not honor the directory's ACL.
    await fs.rmdir(await fs.mkdtemp(path.join(dir, '.bonfire-update-')));
    return executable;
  }
  const contents = path.dirname(dir);
  const bundle = path.dirname(contents);
  if (path.basename(dir) !== 'MacOS' || path.basename(contents) !== 'Contents' || !bundle.endsWith('.app')) return null;
  const parent = path.dirname(bundle);
  if (parent !== '/Applications' && parent !== path.join(app.getPath('home'), 'Applications')) return null;
  await fs.access(parent, constants.W_OK | constants.X_OK);
  return bundle;
}

async function extractMac({ file, dir }, release, signal) {
  const extract = path.join(dir, 'extract');
  await runFile('/usr/bin/ditto', ['-x', '-k', file, extract], { timeout: 5 * 60_000, signal });
  const bundle = path.join(extract, 'Bonfire.app');
  await verifyMacBundle(bundle, release);
  return bundle;
}

async function verifyMacBundle(bundle, release) {
  const plist = path.join(bundle, 'Contents', 'Info.plist');
  const { stdout } = await runFile('/usr/bin/plutil', ['-convert', 'json', '-o', '-', plist]);
  const info = JSON.parse(stdout);
  const packaged = JSON.parse(await fs.readFile(path.join(bundle, 'Contents', 'Resources', 'app.asar', 'package.json')));
  if (info.CFBundleIdentifier !== bundleId || info.CFBundleShortVersionString !== release.version ||
      packaged.version !== release.version || Number(packaged.bonfireBuild) !== release.build) {
    throw new Error('macOS bundle does not match the desktop release');
  }
  // The release key already vouches for the archive. This catches an
  // extraction that broke the code signature, which macOS would otherwise
  // only report when the replaced app fails to open.
  await runFile('/usr/bin/codesign', ['--verify', '--deep', '--strict', bundle], { timeout: 5 * 60_000 });
}

async function detached(command, args, stdio = 'ignore') {
  const child = spawn(command, args, { detached: true, windowsHide: true, stdio });
  await once(child, 'spawn');
  child.unref();
}

async function installMac(pending, target, { root, reopen, handoff, signal }) {
  // The download and Applications can be on different volumes. Stage beside
  // the existing bundle so the helper only has to rename directories.
  const stage = await fs.mkdtemp(path.join(path.dirname(target), '.bonfire-update-'));
  let handedOff = false;
  try {
    await runFile('/usr/bin/ditto', [pending.bundle, path.join(stage, 'Bonfire.app')], { timeout: 5 * 60_000, signal });
    const helper = await fs.readFile(path.join(__dirname, 'update-mac.sh'), 'utf8');
    await trimInstallLog(root);
    const log = await fs.open(path.join(root, 'install.log'), 'a', 0o600);
    try {
      handedOff = await handoff(() => detached('/bin/sh',
        ['-c', helper, 'bonfire-update', String(process.pid), target, stage, pending.dir, path.dirname(root), reopen ? '1' : '0'],
        ['ignore', log.fd, log.fd]));
    } finally {
      await log.close().catch(report);
    }
  } finally {
    if (!handedOff) await remove(stage);
  }
}

function installUpdate(pending, target, options) {
  if (pending.bundle) return installMac(pending, target, options);
  const args = ['/S', ...(options.reopen ? ['--force-run'] : []), '--updated'];
  return options.handoff(() => detached(pending.file, args));
}

function report(error) {
  console.warn(`[desktop update] ${error.message}`);
}

async function remove(dir) {
  if (dir) await disk.rm(dir, { recursive: true, force: true }).catch(report);
}

function downloadDir(root, dir) {
  if (typeof dir !== 'string') return;
  const name = path.basename(dir);
  if (name.startsWith('download-') && dir === path.join(root, name)) return dir;
}

async function removeOtherDownloads(root, pending) {
  const entries = await fs.readdir(root, { withFileTypes: true }).catch((error) => {
    if (error.code !== 'ENOENT') throw error;
    return [];
  });
  for (const entry of entries) {
    if ((!entry.isDirectory() && !entry.isSymbolicLink()) || !entry.name.startsWith('download-')) continue;
    const dir = path.join(root, entry.name);
    if (dir !== pending) await remove(dir);
  }
}

async function statIfPresent(file) {
  return fs.lstat(file).catch((error) => {
    if (error.code !== 'ENOENT') throw error;
    return null;
  });
}

async function trimInstallLog(root) {
  const file = path.join(root, 'install.log');
  const info = await statIfPresent(file);
  if (info?.isFile() && info.size >= maxInstallLog) await fs.truncate(file, 0);
}

async function verifyPackage(file, pending, signal) {
  const info = await fs.lstat(file);
  if (!info.isFile() || info.size !== pending.size) throw new Error('invalid pending desktop package');
  const hash = createHash('sha256');
  let size = 0;
  for await (const chunk of createReadStream(file, { signal })) {
    size += chunk.length;
    if (size > pending.size) throw new Error('pending desktop package exceeds its reported size');
    hash.update(chunk);
  }
  if (size !== pending.size || hash.digest('hex') !== pending.hash) {
    throw new Error('pending desktop package size or SHA-256 mismatch');
  }
}

class Updater {
  constructor({
    app, space, token, windowVisible, changed, canAutoApply = () => true,
    root = path.join(app.getPath('userData'), 'updates'), platform = platforms[`${process.platform}-${process.arch}`],
    build = Number(bonfireBuild), now = Date.now, timers = globalThis,
    install = installUpdate, target = () => installedPath(app), verifyBundle = verifyMacBundle,
  }) {
    Object.assign(this, { app, space, token, windowVisible, changed, canAutoApply,
      root, platform, build, now, timers, install, target, verifyBundle });
    this.pendingFile = path.join(root, 'pending.json');
    this.marker = path.join(root, 'start-hidden');
    this.controller = new AbortController();
    this.pending = null;
    this.checking = null;
    this.applying = false;
    this.applyRequested = false;
    this.lastCheck = -Infinity;
    this.launchTimer = null;
    this.periodicTimer = null;
    this.quitTimer = null;
    this.quitController = null;
    this.shuttingDown = false;
  }

  enabled() {
    return this.app.isPackaged && this.platform && Number.isSafeInteger(this.build) && this.build > 0;
  }

  start() {
    if (!this.enabled()) {
      report(new Error('automatic updates need a packaged desktop build'));
      return;
    }
    if (this.launchTimer !== null || this.periodicTimer !== null || this.controller.signal.aborted) return;
    this.launchTimer = this.timers.setTimeout(() => {
      this.launchTimer = null;
      this.periodicTimer = this.timers.setInterval(() => void this.check(), checkInterval);
      void this.check();
    }, firstCheck);
  }

  stop() {
    this.timers.clearTimeout(this.launchTimer);
    this.timers.clearInterval(this.periodicTimer);
    this.launchTimer = null;
    this.periodicTimer = null;
    this.controller.abort();
  }

  nudge(reason) {
    const interval = reason === 'fleet' ? fleetInterval : nudgeInterval;
    if (this.periodicTimer !== null && this.now() - this.lastCheck >= interval) void this.check();
  }

  observeFleet(space, machines) {
    if (space !== this.space()) return;
    let highest = 0n;
    for (const { latestBuild } of machines) {
      if (latestBuild > highest) highest = latestBuild;
    }
    if (this.fleetSpace !== space) {
      // Establish a baseline on the first fleet frame from this hub.
      this.fleetSpace = space;
      this.fleetBuild = highest;
    } else if (highest > this.fleetBuild) {
      this.fleetBuild = highest;
      this.nudge('fleet');
    }
  }

  async savePending(pending) {
    const temp = `${this.pendingFile}.tmp`;
    try {
      await fs.writeFile(temp, JSON.stringify(pending), { flag: 'wx', mode: 0o600 });
      await fs.rename(temp, this.pendingFile);
    } finally {
      await remove(temp);
    }
    const old = this.pending;
    this.pending = pending;
    if (old?.dir !== pending.dir) await remove(old?.dir);
  }

  async discardPending() {
    const old = this.pending;
    this.pending = null;
    await remove(this.pendingFile);
    await remove(downloadDir(this.root, old?.dir));
  }

  async cleanup() {
    if (this.pending && this.pending.build <= this.build) {
      await this.discardPending();
      this.changed();
    }
    await removeOtherDownloads(this.root, this.pending?.dir);
    await remove(`${this.pendingFile}.tmp`);
    await trimInstallLog(this.root);
  }

  async validatePending(pending) {
    if (!Number.isSafeInteger(pending?.build) || pending.build <= this.build ||
        typeof pending.version !== 'string' || !pending.version ||
        typeof pending.hash !== 'string' || !/^[a-f0-9]{64}$/.test(pending.hash) ||
        !Number.isSafeInteger(pending.size) || pending.size <= 0 || pending.size > maxPackage ||
        !downloadDir(this.root, pending.dir) || pending.file !== path.join(pending.dir, this.platform.file)) {
      throw new Error('invalid or obsolete pending desktop update');
    }
    if (!(await fs.lstat(pending.dir)).isDirectory()) throw new Error('invalid pending desktop download directory');
    await verifyPackage(pending.file, pending, this.controller.signal);
    if (this.platform.name === 'desktop-darwin-arm64') {
      const bundle = path.join(pending.dir, 'extract', 'Bonfire.app');
      if (pending.bundle !== bundle || !(await fs.lstat(path.dirname(bundle))).isDirectory() ||
          !(await fs.lstat(bundle)).isDirectory()) throw new Error('invalid pending macOS bundle');
      await this.verifyBundle(bundle, pending);
    } else if (pending.bundle !== undefined) {
      throw new Error('unexpected bundle in pending desktop update');
    }
  }

  async applyAtStartup() {
    if (!this.enabled()) return false;
    try {
      const info = await statIfPresent(this.pendingFile);
      if (info) {
        if (!info.isFile() || info.size > maxMetadata) throw new Error('invalid pending desktop update record');
        this.pending = JSON.parse(await fs.readFile(this.pendingFile, 'utf8'));
        await this.validatePending(this.pending);
      }
    } catch (error) {
      if (this.controller.signal.aborted) return false;
      report(error);
      await this.discardPending();
    }
    await this.cleanup().catch(report);
    const applied = await this.applyPending({ reopen: true });
    if (applied) this.app.quit();
    return applied;
  }

  async consumeStartHidden() {
    try {
      const info = await statIfPresent(this.marker);
      if (!info?.isFile() || info.size > 32) return false;
      const timestamp = Number(await fs.readFile(this.marker, 'utf8'));
      const age = this.now() - timestamp;
      return timestamp > 0 && age >= 0 && age < hiddenLifetime;
    } catch (error) {
      report(error);
      return false;
    } finally {
      await remove(this.marker);
    }
  }

  check() {
    if (!this.enabled() || this.checking || this.applying || this.controller.signal.aborted || this.shuttingDown) return;
    this.lastCheck = this.now();
    this.checking = this.downloadUpdate().finally(() => {
      this.checking = null;
      if (!this.applyRequested) void this.visibilityChanged();
    });
    return this.checking;
  }

  async downloadUpdate() {
    let agent;
    let staged;
    try {
      await this.cleanup();
      const space = this.space();
      if (!space || this.controller.signal.aborted) return;
      if (!await this.target()) throw new Error('automatic updates need a writable installed app');
      const keys = releaseKeys(bonfireReleaseKeys);
      if (!keys.length) throw new Error('no desktop release keys');
      const token = await this.token(space);
      agent = verifiedAgent(space.pin, new URL(space.origin).hostname.replace(/^\[|\]$/g, ''));
      const get = (resource, timeout) => request(space.origin, resource, {
        agent, headers: { Authorization: `Bonfire ${token}` },
        signal: AbortSignal.any([this.controller.signal, timeout]),
      });
      const release = await getRelease(get, this.platform, this.pending?.build ?? this.build, keys);
      if (!release) return;
      staged = await download(get, this.platform, release, this.root, AbortSignal.timeout(30 * 60_000));
      if (this.platform.name === 'desktop-darwin-arm64') staged.bundle = await extractMac(staged, release, this.controller.signal);
      if (this.controller.signal.aborted || this.space() !== space) return;
      await this.savePending({ ...staged, ...release });
      staged = null;
      this.changed();
    } catch (error) {
      if (!this.controller.signal.aborted) report(error);
    } finally {
      agent?.destroy();
      await remove(staged?.dir);
    }
  }

  visibilityChanged() {
    return this.apply();
  }

  async apply(explicit = false) {
    if (!this.pending) return false;
    if (this.checking) {
      if (!explicit || this.applyRequested) return false;
      this.applyRequested = true;
      await this.checking;
      this.applyRequested = false;
    }
    const applied = await this.applyPending({ reopen: true, hidden: !explicit });
    if (applied) this.app.quit();
    return applied;
  }

  systemShutdown() {
    this.shuttingDown = true;
    this.quitController?.abort();
  }

  beforeQuit(event) {
    if (this.shuttingDown) return;
    if (this.quitTimer !== null) {
      event.preventDefault();
      return;
    }
    if (!this.pending || this.applying || this.controller.signal.aborted) return;
    event.preventDefault();
    this.stop();
    const controller = this.quitController = new AbortController();
    const deadline = this.now() + quitTimeout;
    const finish = () => {
      if (this.quitTimer === null) return;
      this.timers.clearTimeout(this.quitTimer);
      this.quitTimer = null;
      this.quitController = null;
      controller.abort();
      this.app.quit();
    };
    this.quitTimer = this.timers.setTimeout(finish, quitTimeout);
    void this.applyOnQuit(controller.signal, deadline).finally(finish);
  }

  async applyOnQuit(signal, deadline) {
    // A check may already be committing a newer pending record.
    await this.checking;
    await this.applyPending({ reopen: false, signal, deadline });
  }

  async applyPending({ reopen, hidden = false, signal = this.controller.signal, deadline = Infinity }) {
    const pending = this.pending;
    const interrupted = () => signal.aborted || this.shuttingDown || this.now() >= deadline;
    const mayApply = () => !interrupted() &&
      (!hidden || (this.canAutoApply() && !this.windowVisible()));
    if (!pending || this.applying || !mayApply()) return false;
    this.applying = true;
    let wroteMarker = false;
    let handedOff = false;
    try {
      this.changed();
      const target = await this.target();
      if (!target) throw new Error('automatic updates need a writable installed app');
      if (mayApply()) {
        await this.install(pending, target, { root: this.root, reopen, signal, handoff: async (launch) => {
          if (!mayApply()) return false;
          if (hidden) {
            wroteMarker = true;
            await fs.writeFile(this.marker, String(this.now()), { mode: 0o600 });
          }
          if (!mayApply()) return false;
          await launch();
          handedOff = true;
          return true;
        } });
      }
      if (handedOff) {
        this.pending = null;
        await remove(this.pendingFile);
      }
    } catch (error) {
      if (!interrupted()) {
        report(error);
        await this.discardPending();
      }
    } finally {
      if (!handedOff && wroteMarker) await remove(this.marker);
      this.applying = false;
      this.changed();
    }
    return handedOff;
  }
}

module.exports = { Updater, download, releaseKeys, updateSpace, verifyRelease };
