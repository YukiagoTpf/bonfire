const { createHash } = require('node:crypto');
const { execFileSync, spawnSync } = require('node:child_process');
const { createReadStream, existsSync } = require('node:fs');
const { homedir } = require('node:os');
const path = require('node:path');
const checksums = require('electron/checksums.json');
const { version } = require('electron/package.json');

function macIdentity() {
  const keychain = path.join(homedir(), 'Library/Keychains/login.keychain-db');
  if (!existsSync(keychain)) return '-';
  const identities = execFileSync('/usr/bin/security', ['find-identity', '-v', '-p', 'codesigning', keychain], { encoding: 'utf8' });
  return /^\s*\d+\) ([0-9A-F]{40}) "Developer ID Application:/m.exec(identities)?.[1] ?? '-';
}

async function pack() {
  const platform = process.argv[2];
  if (platform !== 'mac' && platform !== 'win') throw new Error('expected the mac or win target');
  const mac = platform === 'mac';
  const arch = mac ? 'arm64' : 'x64';
  const root = path.resolve(__dirname, '../../..');
  const read = (file, args) => execFileSync(file, args, { cwd: root, encoding: 'utf8' }).trim();
  const buildNumber = Number(process.env.BONFIRE_DESKTOP_BUILD || read('git', ['rev-list', '--count', 'HEAD']));
  const releaseKeys = process.env.BONFIRE_DESKTOP_RELEASE_KEYS || read('go', ['run', './tools/releasekey', 'public-keys']);
  if (!Number.isSafeInteger(buildNumber) || buildNumber <= 0) throw new Error('invalid desktop build number');
  const args = [`--${platform}`, mac ? 'zip' : 'nsis', `--${arch}`, '--publish', 'never',
    `--config.extraMetadata.bonfireBuild=${buildNumber}`, `--config.extraMetadata.bonfireReleaseKeys=${releaseKeys}`];
  if (mac) args.push(`-c.mac.identity=${macIdentity()}`);

  const cache = path.resolve('.cache/runtime');
  const archive = `electron-v${version}-${mac ? 'darwin' : 'win32'}-${arch}.zip`;
  const runtime = path.join(cache, archive);
  if (existsSync(runtime)) {
    const digest = createHash('sha256');
    for await (const chunk of createReadStream(runtime)) digest.update(chunk);
    if (digest.digest('hex') !== checksums[archive]) throw new Error(`Electron runtime checksum mismatch: ${archive}`);
    args.push(`--config.electronDist=${cache}`);
  }
  const build = spawnSync(process.execPath, [require.resolve('electron-builder/cli.js'), ...args, ...process.argv.slice(3)], {
    stdio: 'inherit',
  });
  if (build.error) throw build.error;
  process.exitCode = build.status ?? 1;
}

pack().catch((error) => { console.error(error.message); process.exitCode = 1; });
