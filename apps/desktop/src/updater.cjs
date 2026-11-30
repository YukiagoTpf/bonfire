const { execFile, spawn } = require('node:child_process');
const { createHash, createPublicKey, verify } = require('node:crypto');
const { once } = require('node:events');
const { constants, createWriteStream } = require('node:fs');
const fs = require('node:fs/promises');
const path = require('node:path');
const { pipeline } = require('node:stream/promises');
const { promisify } = require('node:util');
const { request, verifiedAgent } = require('./network.cjs');
const { bonfireBuild, bonfireReleaseKeys } = require('../package.json');

const runFile = promisify(execFile);
const firstCheck = 15_000;
const checkInterval = 6 * 60 * 60_000;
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

async function extractMac({ file, dir }, release) {
  const extract = path.join(dir, 'extract');
  await runFile('/usr/bin/ditto', ['-x', '-k', file, extract], { timeout: 5 * 60_000 });
  const bundle = path.join(extract, 'Bonfire.app');
  const plist = path.join(bundle, 'Contents', 'Info.plist');
  const { stdout } = await runFile('/usr/bin/plutil', ['-convert', 'json', '-o', '-', plist]);
  const info = JSON.parse(stdout);
  const packaged = JSON.parse(await fs.readFile(path.join(bundle, 'Contents', 'Resources', 'app.asar', 'package.json')));
  if (info.CFBundleIdentifier !== bundleId || info.CFBundleShortVersionString !== release.version ||
      packaged.version !== release.version || Number(packaged.bonfireBuild) !== release.build) {
    throw new Error('macOS bundle does not match the desktop release');
  }
  return bundle;
}

async function detached(command, args, stdio = 'ignore') {
  const child = spawn(command, args, { detached: true, windowsHide: true, stdio });
  await once(child, 'spawn');
  child.unref();
}

async function installMac(pending, target, root, mayApply) {
  // The download and Applications can be on different volumes. Stage beside
  // the existing bundle so the helper only has to rename directories.
  const stage = await fs.mkdtemp(path.join(path.dirname(target), '.bonfire-update-'));
  let handedOff = false;
  try {
    await runFile('/usr/bin/ditto', [pending.bundle, path.join(stage, 'Bonfire.app')], { timeout: 5 * 60_000 });
    const helper = await fs.readFile(path.join(__dirname, 'update-mac.sh'), 'utf8');
    const log = await fs.open(path.join(root, 'install.log'), 'a', 0o600);
    try {
      if (!mayApply()) return false;
      await detached('/bin/sh', ['-c', helper, 'bonfire-update', String(process.pid), target, stage, pending.dir, path.dirname(root)],
        ['ignore', log.fd, log.fd]);
      handedOff = true;
      return true;
    } finally {
      await log.close().catch(report);
    }
  } finally {
    if (!handedOff) await remove(stage);
  }
}

function report(error) {
  console.warn(`[desktop update] ${error.message}`);
}

async function remove(dir) {
  if (dir) await fs.rm(dir, { recursive: true, force: true }).catch(report);
}

async function removeOldDownloads(root, pending) {
  const entries = await fs.readdir(root, { withFileTypes: true }).catch((error) => {
    if (error.code !== 'ENOENT') throw error;
    return [];
  });
  const cutoff = Date.now() - 2 * 24 * 60 * 60_000;
  for (const entry of entries) {
    if (!entry.isDirectory() || !entry.name.startsWith('download-')) continue;
    const dir = path.join(root, entry.name);
    if (dir === pending) continue;
    if ((await fs.stat(dir)).mtimeMs < cutoff) await remove(dir);
  }
}

class Updater {
  constructor({ app, space, token, windowVisible, changed }) {
    Object.assign(this, { app, space, token, windowVisible, changed });
    this.platform = platforms[`${process.platform}-${process.arch}`];
    this.root = path.join(app.getPath('userData'), 'updates');
    this.build = Number(bonfireBuild);
    this.controller = new AbortController();
    this.pending = null;
    this.checking = false;
    this.applying = false;
    this.applyRequested = false;
  }

  start() {
    if (!this.app.isPackaged || !this.platform || !Number.isSafeInteger(this.build) || this.build <= 0) {
      report(new Error('automatic updates need a packaged desktop build'));
      return;
    }
    this.timer = setTimeout(() => {
      void this.check();
      this.timer = setInterval(() => void this.check(), checkInterval);
    }, firstCheck);
  }

  stop() {
    clearTimeout(this.timer);
    this.controller.abort();
    if (!this.applying) void remove(this.pending?.dir);
  }

  async check() {
    if (this.checking || this.applying || this.controller.signal.aborted) return;
    this.checking = true;
    let agent;
    let staged;
    try {
      const space = this.space();
      if (this.pending && this.pending.space !== space) {
        const old = this.pending;
        this.pending = null;
        this.changed(null);
        await remove(old.dir);
      }
      const target = await installedPath(this.app);
      if (!target) throw new Error('automatic updates need a writable installed app');
      await removeOldDownloads(this.root, this.pending?.dir);
      if (!space) return;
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
      if (process.platform === 'darwin') staged.bundle = await extractMac(staged, release);
      if (this.controller.signal.aborted || this.space() !== space) return;
      const old = this.pending;
      this.pending = { ...staged, ...release, space };
      staged = null;
      this.changed(release.build);
      await remove(old?.dir);
    } catch (error) {
      if (!this.controller.signal.aborted) report(error);
    } finally {
      agent?.destroy();
      await remove(staged?.dir);
      this.checking = false;
      if (this.applyRequested) {
        this.applyRequested = false;
        void this.apply(true);
      } else {
        this.visibilityChanged();
      }
    }
  }

  visibilityChanged() {
    if (!this.windowVisible()) void this.apply();
  }

  async apply(explicit = false) {
    const pending = this.pending;
    const mayApply = () => !this.controller.signal.aborted && this.space() === pending?.space &&
      (explicit || !this.windowVisible());
    if (!pending || this.applying || !mayApply()) return;
    if (this.checking) {
      this.applyRequested ||= explicit;
      return;
    }
    this.applying = true;
    try {
      const target = await installedPath(this.app);
      if (!target) throw new Error('automatic updates need a writable installed app');
      if (!mayApply()) return;
      if (process.platform === 'darwin') {
        if (!(await installMac(pending, target, this.root, mayApply))) {
          if (!this.controller.signal.aborted && this.space() === pending.space) this.changed(pending.build);
          return;
        }
      } else {
        await detached(pending.file, ['/S', '--force-run', '--updated']);
      }
      this.pending = null;
      this.app.quit();
    } catch (error) {
      this.pending = null;
      this.changed(null);
      await remove(pending.dir);
      report(error);
    } finally {
      this.applying = false;
      if (this.controller.signal.aborted) await remove(this.pending?.dir);
    }
  }
}

module.exports = { Updater, download, releaseKeys, updateSpace, verifyRelease };
