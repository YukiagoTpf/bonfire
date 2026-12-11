const assert = require('node:assert/strict');
const { execFileSync, spawn } = require('node:child_process');
const { createHash } = require('node:crypto');
const { createReadStream } = require('node:fs');
const { copyFile, mkdir, mkdtemp, open, readFile, readdir, realpath, rm, writeFile } = require('node:fs/promises');
const path = require('node:path');
const { chromium } = require('../../web/node_modules/playwright');
const { createRig, until } = require('./open-session-rig.cjs');
const desktop = path.resolve(__dirname, '..');
const repo = path.resolve(desktop, '../..');
const pkg = require('../package.json');
const binary = 'Contents/MacOS/Bonfire';
const platform = 'desktop-darwin-arm64';
const archive = platform + '.zip';
const daemonName = 'bonfire-darwin-arm64';
const timeout = 120_000;
const keep = process.env.KEEP === '1';

const run = (command, args, options = {}) => execFileSync(command, args, {
  cwd: repo, encoding: 'utf8', timeout: 300_000, ...options,
})?.trim();
const json = async (file) => JSON.parse(await readFile(file, 'utf8'));
const writeJSON = (file, value) => writeFile(file, JSON.stringify(value), { mode: 0o600 });
const readIfPresent = (file) => readFile(file, 'utf8').catch((error) => {
  if (error.code !== 'ENOENT') throw error;
  return '';
});

async function packageBuild(root, build, commit, keys) {
  const output = path.join(root, 'build-' + build);
  const daemonDir = path.join(root, 'daemon-' + build);
  const config = path.join(root, 'builder.json');
  await writeJSON(config, {
    ...pkg.build,
    mac: { ...pkg.build.mac, extraResources: [{ from: daemonDir, to: 'daemon' }] },
    files: [...pkg.build.files, 'scripts/update-smoke-entry.cjs'],
    extraMetadata: { main: 'scripts/update-smoke-entry.cjs', bonfireSmokeRoot: root },
  });
  const env = { ...process.env, BONFIRE_MAC_SIGN_IDENTITY: '-', BONFIRE_MAC_NOTARIZE: '0',
    BONFIRE_DESKTOP_OUTPUT: output, BONFIRE_DESKTOP_BUILD: String(build), BONFIRE_DESKTOP_RELEASE_KEYS: keys };
  for (const name of ['MAKEFLAGS', 'MFLAGS', 'MAKEOVERRIDES', 'BONFIRE_SIGNING_KEY']) delete env[name];
  run('make', ['desktop-daemon-mac', `DESKTOP_DAEMON_MAC_DIR=${daemonDir}`, `BUILD=${build}`,
    `VERSION=${commit}`, `RELEASE_PUBKEYS=${keys}`], {
    env, stdio: 'inherit', encoding: undefined,
  });
  run(process.execPath, ['scripts/package.cjs', 'mac', '--config', config], {
    cwd: desktop, env, stdio: 'inherit', encoding: undefined,
  });
  return {
    zip: path.join(output, `Bonfire-Desktop-${pkg.version}-mac-arm64.zip`),
    app: path.join(output, 'mac-arm64', 'Bonfire.app'),
  };
}

async function digest(file) {
  const sum = createHash('sha256');
  for await (const chunk of createReadStream(file)) sum.update(chunk);
  return sum.digest('hex');
}

async function makeDist(dir, bundle, daemon, build, commit, privateKey, keys) {
  await mkdir(dir);
  await copyFile(bundle, path.join(dir, archive));
  await copyFile(daemon, path.join(dir, daemonName));
  await writeJSON(path.join(dir, 'dist.json'), { version: commit, build, commit, desktop_version: pkg.version });
  const sums = await Promise.all([archive, daemonName, 'dist.json'].map(async (name) =>
    `${await digest(path.join(dir, name))}  ${name}\n`));
  await writeFile(path.join(dir, 'SHA256SUMS'), sums.join(''));
  run('go', ['run', '-ldflags', `-X github.com/YukiagoTpf/bonfire/internal/dist.releaseKeys=${keys}`,
    './tools/releasekey', 'sign', privateKey, dir]);
  return dir;
}

async function assertClean(profile) {
  await until(async () => {
    const entries = await readdir(path.join(profile, 'updates'));
    return !entries.some((name) => name.startsWith('download-') || name.startsWith('pending.json'));
  }, 'download and pending update files to be removed');
}

const bootstrap = (page) => page.evaluate(() => window.bonfireDesktop.bootstrap());
const project = (page) => page.getByRole('button', { name: /^sample-active(，|$)/u });

async function scenario(home, old, builds, rigs, release, mode) {
  const profile = path.join(home, 'profile');
  const applications = path.join(home, 'Applications');
  const target = path.join(applications, 'Bonfire.app');
  const exe = path.join(target, binary);
  const pending = path.join(profile, 'updates', 'pending.json');
  const spacesFile = path.join(profile, 'spaces.json');
  const log = path.join(home, 'events.ndjson');
  const portFile = path.join(profile, 'DevToolsActivePort');
  const connections = [];
  await mkdir(applications, { recursive: true, mode: 0o700 });
  await mkdir(profile, { mode: 0o700 });
  await writeJSON(path.join(home, 'environment.json'), rigs[0].env);
  run('/usr/bin/ditto', ['-x', '-k', old.zip, applications]);

  const events = async () => (await readIfPresent(log)).trim().split('\n').filter(Boolean).map((line) => JSON.parse(line));
  const processes = () => run('/bin/ps', ['-wwaxo', 'pid=,command=']).split('\n').flatMap((line) => {
    const match = /^\s*(\d+) (.*)$/u.exec(line);
    return match && Number(match[1]) > 1 && match[2].startsWith(exe + ' ') ? [Number(match[1])] : [];
  });
  const stop = (pid, signal) => {
    if (processes().includes(pid)) process.kill(pid, signal);
  };
  const helperRunning = () => run('/bin/ps', ['-wwaxo', 'command=']).split('\n')
    .some((line) => line.includes(' bonfire-update ') && line.includes(` ${target} `));
  const exited = (pid) => until(() => !processes().includes(pid), 'old app to quit', timeout);
  const launch = async () => {
    await rm(portFile, { force: true });
    // Spawn the exact bundle path so a running desktop with the same bundle ID
    // cannot receive the first launch, and keep Launch Services for relaunch.
    const child = spawn(exe, [`--user-data-dir=${profile}`, '--use-mock-keychain'], {
      env: { ...rigs[0].env, HOME: home }, stdio: 'ignore',
    });
    await new Promise((resolve, reject) => {
      child.once('spawn', resolve);
      child.once('error', reject);
    });
    return child.pid;
  };
  const windowFor = async (build, after = 0) => {
    const created = await until(async () => (await events()).slice(after)
      .find((entry) => entry.event === 'window' && entry.build === build && processes().includes(entry.pid)),
    `build ${build} to create a window`, timeout);
    const port = await until(async () => Number((await readIfPresent(portFile)).split('\n')[0]), 'local DevTools port');
    const browser = await chromium.connectOverCDP(`http://127.0.0.1:${port}`, { timeout: 10_000 });
    connections.push(browser);
    const context = browser.contexts()[0];
    const page = await until(async () => {
      for (const candidate of context.pages()) {
        if (!candidate.url().startsWith('bonfire-app:')) continue;
        const state = await bootstrap(candidate).catch(() => null);
        if (state && (state.current?.id ?? null) === state.active) return candidate;
      }
    }, 'active app renderer');
    return { pid: created.pid, page, context };
  };
  const assertBuild = async (pid, build) => {
    assert.ok(processes().includes(pid), 'expected desktop process is missing');
    const start = (await events()).find((entry) => entry.pid === pid && entry.event === 'start');
    assert.deepEqual(start, { pid, build, event: 'start', detail: { version: pkg.version, profile, executable: exe } });
    const info = JSON.parse(run('/usr/bin/plutil', ['-convert', 'json', '-o', '-', path.join(target, 'Contents/Info.plist')]));
    assert.equal(info.CFBundleIdentifier, pkg.build.appId);
    assert.equal(info.CFBundleShortVersionString, pkg.version);
  };
  const pair = async (app) => {
    let page = app.page;
    assert.deepEqual((await bootstrap(page)).spaces, []);
    for (const rig of rigs) {
      const next = app.context.waitForEvent('page');
      await page.evaluate((invite) => window.bonfireDesktop.pair(invite), rig.inviteDesktop());
      page = await next;
      await project(page).waitFor();
    }
    const before = await bootstrap(page);
    assert.equal(before.spaces.length, rigs.length);
    return before;
  };
  async function confirmPairing(app, before, sealed) {
    // Startup can select the local daemon's space. The saved pairing entries
    // themselves, including their encrypted credentials, must be identical.
    assert.ok(JSON.stringify((await json(spacesFile)).spaces) === sealed, 'saved pairing entries changed');
    let page = app.page;
    // Rendering a known project in each space requires authenticating with
    // the saved device token and getting a fleet from that Firelink.
    for (const space of before.spaces) {
      const current = await bootstrap(page);
      assert.deepEqual(current.spaces, before.spaces);
      if (current.current.id !== space.id) {
        await page.evaluate((id) => window.bonfireDesktop.switchSpace(id), space.id);
        page = await until(async () => {
          for (const candidate of app.context.pages()) {
            if ((await bootstrap(candidate).catch(() => null))?.current?.id === space.id &&
                await project(candidate).isVisible()) return candidate;
          }
        }, 'saved space to reconnect');
      }
      await project(page).waitFor();
    }
  }
  try {
    const setup = await launch();
    const first = await windowFor(builds.old);
    assert.equal(first.pid, setup);
    const before = await pair(first);
    // Start the measured run with a paired profile and a published release,
    // so the updater's initial check has both regardless of pairing speed.
    stop(setup, 'SIGTERM');
    await exited(setup);
    const sealed = JSON.stringify((await json(spacesFile)).spaces);
    rigs[0].publish(release);
    if (mode === 'tampered') {
      const file = await open(path.join(rigs[0].releaseDir, platform, builds.next + '.pkg'), 'r+');
      try {
        const byte = Buffer.alloc(1);
        assert.equal((await file.read(byte, 0, 1, 0)).bytesRead, 1);
        byte[0] ^= 1;
        await file.write(byte, 0, 1, 0);
      } finally {
        await file.close();
      }
    }
    const measured = (await events()).length;
    const oldPid = await launch();
    const app = await windowFor(builds.old, measured);
    assert.equal(app.pid, oldPid);
    await assertBuild(oldPid, builds.old);
    const button = (page) => page.getByRole('button', { name: `新版本 build ${builds.next} 已就绪 · 重启更新` });
    const expectedWarning = {
      tampered: 'desktop package size or SHA-256 mismatch',
      'older-bundle': 'macOS bundle does not match the desktop release',
    }[mode];
    if (expectedWarning) {
      await until(async () => (await events()).some((entry) =>
        entry.pid === oldPid && entry.event === 'warning' && entry.detail.endsWith(expectedWarning)),
      expectedWarning, timeout);
      await assertBuild(oldPid, builds.old);
      assert.equal(await button(app.page).count(), 0);
      await assertClean(profile);
      await confirmPairing(app, before, sealed);
      return;
    }
    await button(app.page).waitFor({ timeout });
    assert.equal((await json(pending)).build, builds.next);
    const handoff = (await events()).length;
    if (mode === 'title-bar') {
      await button(app.page).click();
    } else if (mode === 'quit') {
      stop(oldPid, 'SIGTERM');
      await exited(oldPid);
      await until(async () => (await readdir(path.join(profile, 'updates'))).includes('install.log'), 'quit installer handoff');
      await until(() => !helperRunning(), 'quit installer to finish', timeout);
      assert.deepEqual(processes(), [], 'quit installer unexpectedly reopened the app');
      assert.equal((await events()).length, handoff, 'quit installer started another app');
      await launch();
    } else {
      // Abrupt exit leaves the real pending record, as an interrupted logout
      // would. Normal Cmd+Q already installs during the quit path above.
      stop(oldPid, 'SIGKILL');
      await exited(oldPid);
      assert.equal((await json(pending)).build, builds.next);
      await launch();
    }
    await exited(oldPid);
    const next = await windowFor(builds.next, handoff);
    const afterHandoff = (await events()).slice(handoff);
    assert.equal(afterHandoff.find((entry) => entry.event === 'window')?.build, builds.next);
    if (mode === 'startup') assert.equal(afterHandoff[0]?.build, builds.old, 'startup must first run the old bundle');
    await assertBuild(next.pid, builds.next);
    await confirmPairing(next, before, sealed);
    await until(() => !helperRunning(), 'relaunch installer to finish', timeout);
    assert.equal((await readFile(path.join(profile, 'updates', 'install.log'), 'utf8')).trim(), '');
    await assertClean(profile);
  } finally {
    for (const pid of processes()) stop(pid, 'SIGKILL');
    await until(() => !helperRunning(), 'installer to finish during cleanup', timeout);
    for (const pid of processes()) stop(pid, 'SIGKILL');
    await until(() => processes().length === 0, 'fixture apps to exit');
    for (const connection of connections) await connection.close();
  }
}

async function main() {
  assert.equal(process.platform + '-' + process.arch, 'darwin-arm64', 'run on Apple Silicon macOS');
  const root = await realpath(await mkdtemp('/tmp/bonfire-desktop-update-'));
  const privateKey = path.join(root, 'release.pem');
  const builds = { old: Number(run('git', ['rev-list', '--count', 'HEAD'])) };
  builds.next = builds.old + 1;
  const commit = run('git', ['rev-parse', '--short', 'HEAD']);
  const results = [];
  const cases = ['title-bar', 'quit', 'startup', 'tampered', 'older-bundle'];
  const rigs = [];
  try {
    const keys = run('go', ['run', './tools/releasekey', 'keygen', privateKey]);
    assert.match(keys, /^[A-Za-z0-9+/]{43}=$/u);
    const old = await packageBuild(root, builds.old, commit, keys);
    const next = await packageBuild(root, builds.next, commit, keys);
    const daemon = path.join(next.app, 'Contents/Resources/daemon/bonfire');
    await makeDist(path.join(root, 'old-dist'), old.zip, path.join(old.app, 'Contents/Resources/daemon/bonfire'),
      builds.old, commit, privateKey, keys);
    const dist = await makeDist(path.join(root, 'new-dist'), next.zip, daemon, builds.next, commit, privateKey, keys);
    const wrong = await makeDist(path.join(root, 'older-dist'), old.zip, daemon, builds.next, commit, privateKey, keys);
    const firelink = path.join(root, 'firelink');
    run('go', ['build', '-ldflags', `-X github.com/YukiagoTpf/bonfire/internal/dist.releaseKeys=${keys}`,
      '-o', firelink, './cmd/firelink']);
    for (const name of ['Update Home', 'Update Away']) {
      rigs.push(await createRig({ binary: path.join(old.app, binary), firelink, spaceName: name }));
    }
    // Exercise teardown after the seeding connections have closed. All test
    // scenarios pair through their own desktop clients.
    await Promise.all(rigs.map((rig) => rig.owner.disconnect()));
    for (const mode of cases) {
      console.log('Running ' + mode);
      try {
        for (const name of [platform, daemonName]) {
          for (const suffix of ['.json', '.pkg']) {
            await rm(path.join(rigs[0].releaseDir, name, builds.next + suffix), { force: true });
          }
        }
        await scenario(path.join(root, mode), old, builds, rigs, mode === 'older-bundle' ? wrong : dist, mode);
        results.push({ case: mode, result: 'PASS' });
      } catch (error) {
        results.push({ case: mode, result: 'FAIL', detail: error.message });
        console.error(mode + ': ' + error.message);
      }
    }
  } catch (error) {
    results.push({ case: 'setup', result: 'FAIL', detail: error.message });
    for (const mode of cases) results.push({ case: mode, result: 'SKIP' });
  } finally {
    const cleanup = await Promise.allSettled(rigs.map((rig) => rig.dispose()));
    for (const result of cleanup) {
      if (result.status === 'rejected') results.push({ case: 'cleanup', result: 'FAIL', detail: result.reason.message });
    }
    await rm(privateKey, { force: true });
    if (keep) console.log('Fixture archives, installed apps, profiles and logs: ' + root);
    else await rm(root, { recursive: true, force: true });
    console.table(results);
    if (results.some(({ result }) => result !== 'PASS')) process.exitCode = 1;
  }
}

main().catch((error) => { console.error(error.message); process.exitCode = 1; });
