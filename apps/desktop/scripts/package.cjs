const { createHash } = require('node:crypto');
const { execFileSync, spawnSync } = require('node:child_process');
const { createReadStream, existsSync, mkdtempSync, rmSync } = require('node:fs');
const { homedir, tmpdir } = require('node:os');
const path = require('node:path');
const checksums = require('electron/checksums.json');
const { version } = require('electron/package.json');

// macOS signing (docs/desktop.md section 6). Nothing about the signer is in
// the repository: the identity and the notarytool profile come from the
// environment or the login keychain.
//   BONFIRE_MAC_SIGN_IDENTITY  identity name or SHA-1; "-" forces ad-hoc.
//                              Default: the first Developer ID Application
//                              identity in the login keychain.
//   BONFIRE_MAC_NOTARY_PROFILE notarytool keychain profile (default
//                              bonfire-notary, see `xcrun notarytool
//                              store-credentials`).
//   BONFIRE_MAC_NOTARIZE=0     sign without notarizing (local test builds).
const defaultNotaryProfile = 'bonfire-notary';

function macIdentity() {
  if (process.env.BONFIRE_MAC_SIGN_IDENTITY) return process.env.BONFIRE_MAC_SIGN_IDENTITY;
  const keychain = path.join(homedir(), 'Library/Keychains/login.keychain-db');
  if (!existsSync(keychain)) return '-';
  const identities = execFileSync('/usr/bin/security', ['find-identity', '-v', '-p', 'codesigning', keychain], { encoding: 'utf8' });
  return /^\s*\d+\) ([0-9A-F]{40}) "Developer ID Application:/m.exec(identities)?.[1] ?? '-';
}

function notaryProfile() {
  if (process.env.BONFIRE_MAC_NOTARIZE === '0') return null;
  const profile = process.env.BONFIRE_MAC_NOTARY_PROFILE || defaultNotaryProfile;
  // `history` is the cheapest call that proves the profile exists and its
  // credentials work; failing here beats failing after a long upload.
  const check = spawnSync('/usr/bin/xcrun', ['notarytool', 'history', '--keychain-profile', profile], {
    stdio: 'ignore', timeout: 120_000,
  });
  if (check.status !== 0) {
    throw new Error(`notarytool keychain profile "${profile}" is missing or its credentials fail. ` +
      'Store it with `xcrun notarytool store-credentials`, set BONFIRE_MAC_NOTARY_PROFILE, ' +
      'or set BONFIRE_MAC_NOTARIZE=0 for a signed test package that is not notarized.');
  }
  return profile;
}

function warn(message) {
  console.warn(`\nwarning: ${message}\n`);
}

function run(file, args) {
  execFileSync(file, args, { stdio: ['ignore', 'inherit', 'inherit'] });
}

// Check the archive the updater and users download, not only the app
// electron-builder left behind: extract it the way the updater does, mark it
// quarantined like a browser download, then ask Gatekeeper.
function verifyMacArchive(archive, notarized) {
  const dir = mkdtempSync(path.join(tmpdir(), 'bonfire-mac-verify-'));
  try {
    run('/usr/bin/ditto', ['-x', '-k', archive, dir]);
    const app = path.join(dir, 'Bonfire.app');
    run('/usr/bin/codesign', ['--verify', '--deep', '--strict', '--verbose=2', app]);
    if (!notarized) return;
    run('/usr/bin/xcrun', ['stapler', 'validate', app]);
    run('/usr/bin/xattr', ['-w', 'com.apple.quarantine', `0081;${Math.floor(Date.now() / 1000).toString(16)};Safari;`, app]);
    run('/usr/sbin/spctl', ['--assess', '--type', 'execute', '-vv', app]);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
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
  const output = process.env.BONFIRE_DESKTOP_OUTPUT || 'release';
  if (output !== 'release') args.push(`--config.directories.output=${output}`);
  const env = { ...process.env };
  let notarized = false;
  if (mac) {
    const identity = macIdentity();
    args.push(`-c.mac.identity=${identity}`);
    if (identity === '-') {
      // Under the hardened runtime, library validation refuses the ad-hoc
      // signed Electron Framework (no team ID), and the app cannot start.
      args.push('-c.mac.hardenedRuntime=false');
      warn('no Developer ID Application identity (or BONFIRE_MAC_SIGN_IDENTITY=-); building an ad-hoc signed test package. ' +
        'Gatekeeper blocks it after a download ("damaged" or "cannot verify the developer"). docs/desktop.md section 6.');
    } else {
      args.push('-c.mac.sign=scripts/sign-mac.cjs');
      const profile = notaryProfile();
      if (profile) {
        args.push('-c.mac.notarize=true');
        env.APPLE_KEYCHAIN_PROFILE = profile;
        notarized = true;
      } else {
        warn('BONFIRE_MAC_NOTARIZE=0: signed but not notarized. Gatekeeper blocks it after a download.');
      }
    }
  }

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
    stdio: 'inherit', env,
  });
  if (build.error) throw build.error;
  if (build.status !== 0) {
    process.exitCode = build.status ?? 1;
    return;
  }
  if (mac) {
    const { version: appVersion } = require('../package.json');
    verifyMacArchive(path.resolve(output, `Bonfire-Desktop-${appVersion}-mac-${arch}.zip`), notarized);
  }
}

pack().catch((error) => { console.error(error.message); process.exitCode = 1; });
