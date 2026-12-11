const assert = require('node:assert/strict');
const { execFileSync, spawn } = require('node:child_process');
const { once } = require('node:events');
const { lstat, mkdir, mkdtemp, readFile, realpath, rm, writeFile } = require('node:fs/promises');
const path = require('node:path');
const { DatabaseSync } = require('node:sqlite');
const { setTimeout: pause } = require('node:timers/promises');
const WebSocket = require('ws');
const { pairPost, verifiedAgent } = require('../src/network.cjs');

const infra = '/tmp/open-session-rig';
const repo = path.resolve(__dirname, '../../..');
const envId = 'runtime';
const empty = 'sample-empty';
const active = 'sample-active';
const launcher = 'smoke-agent';
const role = { solo: 0, smith: 1, leader: 2, worker: 3, fireKeeper: 4 };
const ended = 6; // HOST_STATUS_NOT_RUNNING

async function until(check, label, timeout = 12_000) {
  const stop = Date.now() + timeout;
  do {
    const result = await check();
    if (result) return result;
    await pause(100);
  } while (Date.now() < stop);
  throw new Error('Timed out waiting for ' + label);
}

async function protocol() {
  const { create, fromBinary, toBinary } = await import('../../web/node_modules/@bufbuild/protobuf/dist/esm/index.js');
  const { build } = await import('../../web/node_modules/vite/dist/node/index.js');
  const [{ output: [bundle] }] = await build({
    configFile: false, logLevel: 'silent',
    build: { write: false, lib: { entry: path.join(repo, 'apps/web/src/protocol/bonfire/v1/envelope_pb.ts'), formats: ['es'] } },
  });
  const { EnvelopeSchema } = await import('data:text/javascript;base64,' + Buffer.from(bundle.code).toString('base64'));
  const projectSchema = EnvelopeSchema.field.fleetUpdate.message.field.projects.message;
  return {
    encode: (value) => toBinary(EnvelopeSchema, create(EnvelopeSchema, value)),
    decode: (bytes) => fromBinary(EnvelopeSchema, bytes),
    project: (value) => toBinary(projectSchema, create(projectSchema, value)),
  };
}

async function connectOwner(invite, wire, cleanup) {
  const { address: origin, code, pin } = invite;
  const { reply } = await pairPost({ origin, pin }, '/v1/pair', { code, platform: 'ios' }, { status: 200, timeout: 5_000 });
  assert.equal(reply.role, 'owner');
  const agent = verifiedAgent(pin);
  const ws = new WebSocket(new URL('/v1/client', origin.replace(/^https:/, 'wss:')), {
    agent, headers: { Authorization: 'Bonfire ' + reply.token }, handshakeTimeout: 5_000,
  });
  const closed = new Promise((resolve) => ws.once('close', resolve));
  async function disconnect() {
    ws.terminate();
    agent.destroy();
    await closed;
  }
  cleanup.push(disconnect);
  const pending = new Map();
  let fullFleet;
  let fleetCount = 0;
  let pairRequests = [];
  ws.on('error', () => {}); // once('open') and RPC deadlines report connection failures.
  ws.on('message', (data) => {
    const envelope = wire.decode(data);
    if (envelope.body.case === 'fleetUpdate' && envelope.body.value.full) {
      fullFleet = envelope.body.value;
      fleetCount++;
    }
    if (envelope.body.case === 'pairRequestsUpdate') pairRequests = envelope.body.value.pending;
    pending.get(envelope.replyTo)?.(envelope);
  });
  await once(ws, 'open');
  let id = 0n;
  async function call(kind, value) {
    assert.equal(ws.readyState, WebSocket.OPEN, 'owner socket is closed');
    const request = ++id;
    const response = await new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        pending.delete(request);
        reject(new Error(kind + ': owner RPC timed out'));
      }, 25_000);
      pending.set(request, (envelope) => {
        clearTimeout(timer);
        pending.delete(request);
        resolve(envelope);
      });
      ws.send(wire.encode({ v: 1, id: request, body: { case: kind, value } }));
    });
    if (response.error) throw new Error(kind + ': ' + response.error.code + ' ' + response.error.message);
    return response.body.value;
  }
  const welcome = await call('clientHello', {
    protocolVersion: 1, platform: 'ios', deviceId: reply.device_id,
    capabilities: ['ledger', 'teams', 'runtime', 'pair_requests', 'add_project', 'user_leaders'],
  });
  assert.ok(welcome.capabilities.includes('ledger') && welcome.capabilities.includes('teams'));
  return {
    call,
    disconnect,
    async approveSignIn(matchCode) {
      const request = await until(() => pairRequests.find((entry) => entry.matchCode === matchCode), 'matching sign-in request');
      const details = await call('getPairRequest', { requestId: request.requestId });
      assert.equal(details.matchCode, matchCode);
      await call('answerPairRequest', { requestId: request.requestId, approve: true });
    },
    async fleet() {
      const previous = fleetCount;
      await call('subscribe', { topic: 'fleet', since: 0n });
      return until(() => fleetCount > previous && fullFleet, 'full disposable fleet');
    },
  };
}

function seedEmptyProject(file, wire, machineId, dir) {
  // Firelink normally learns projects from session reports. Insert the same
  // records into the stopped fixture database to represent a never-used repo.
  const db = new DatabaseSync(file);
  try {
    const rev = Number(db.prepare("SELECT value FROM meta WHERE key = 'rev'").get()?.value ?? 0) + 1;
    const key = 'example.com/smoke/' + empty;
    const data = wire.project({ id: empty, name: empty, keys: [key], createdAtMs: BigInt(Date.now()),
      locations: [{ machineId, envId, dir }], rev: BigInt(rev) });
    db.exec('BEGIN');
    db.prepare("INSERT INTO objects (kind,key,rev,data,deleted) VALUES ('project',?,?,?,0)").run(empty, rev, data);
    db.prepare('INSERT INTO projects (id,rev,data) VALUES (?,?,?)').run(empty, rev, data);
    db.prepare('INSERT INTO project_keys (repo_key,project_id) VALUES (?,?)').run(key, empty);
    db.prepare("INSERT OR REPLACE INTO meta (key,value) VALUES ('rev',?)").run(String(rev));
    db.exec('COMMIT');
  } finally {
    db.close();
  }
}

async function createRig({ binary, firelink, echoPlugin, spaceName = 'Smoke Firelink', holdReplyFor }) {
  const wire = await protocol();
  await mkdir(infra, { recursive: true, mode: 0o700 });
  const info = await lstat(infra);
  assert.ok(info.isDirectory() && info.uid === process.getuid() && !(info.mode & 0o077),
    'expected an owned private /tmp/open-session-rig directory');
  const root = await realpath(await mkdtemp(path.join(infra, 'run-')));
  const home = path.join(root, 'bonfire');
  const bonfire = path.resolve(path.dirname(binary), '../Resources/daemon/bonfire');
  const holder = path.join(path.dirname(bonfire), 'bonfire-holder');
  const profile = path.join(root, 'profile');
  const config = path.join(root, 'firelink.toml');
  const data = path.join(root, 'hub');
  const fake = path.join(root, 'agy');
  const agentLog = path.join(root, 'team.log');
  const replyGate = path.join(root, 'allow-reply');
  const env = {
    HOME: path.join(root, 'user'), BONFIRE_HOME: home, PATH: root + ':/usr/bin:/bin', TMPDIR: root,
    HERDR_SOCKET_PATH: path.join(root, 'none.sock'), XDG_CONFIG_HOME: path.join(root, 'xdg'),
    GIT_CONFIG_NOSYSTEM: '1', GIT_CONFIG_GLOBAL: '/dev/null', NO_PROXY: '127.0.0.1,localhost',
    SMOKE_BONFIRE: bonfire, SMOKE_AGENT_LOG: agentLog, SMOKE_AGENT_HISTORY: path.join(root, 'agent-history'),
    ...(holdReplyFor ? { SMOKE_AGENT_HOLD_REPLY_FOR: holdReplyFor, SMOKE_AGENT_REPLY_GATE: replyGate } : {}),
  };
  const logs = [];
  const cleanup = [];
  let owner;
  let openOwner;
  const cli = (cmd, args) => execFileSync(cmd, args, { cwd: root, env, encoding: 'utf8', timeout: 15_000 });
  function start(name, cmd, args) {
    const child = spawn(cmd, args, { cwd: root, env, stdio: ['ignore', 'pipe', 'pipe'] });
    let log = '';
    let fault;
    child.once('error', (error) => { fault = error; });
    const closed = new Promise((resolve) => child.once('close', resolve));
    for (const stream of [child.stdout, child.stderr]) stream.on('data', (chunk) => {
      log += chunk;
      for (const line of chunk.toString().trim().split('\n')) logs.push({ source: name, text: line });
    });
    async function stop() {
      if (child.pid > 1 && child.exitCode === null && child.signalCode === null) child.kill('SIGTERM');
      const exited = await Promise.race([closed.then(() => true), pause(3_000, false, { ref: false })]);
      if (!exited && child.pid > 1 && child.exitCode === null && child.signalCode === null) child.kill('SIGKILL');
      await closed;
    }
    cleanup.push(stop);
    return { stop, check() {
      if (fault) throw fault;
      assert.equal(child.exitCode, null, log);
      return log;
    } };
  }

  // Holders intentionally outlive daemon shutdown. End sessions while the hub
  // and daemon still run, then verify no process with this fixture's exact
  // holder/agent arguments remains. These signatures contain the mkdtemp path.
  const remaining = () => execFileSync('/bin/ps', ['-wwaxo', 'pid=,command='], { encoding: 'utf8' }).split('\n')
    .map((line) => line.trim().match(/^(\d+) (.*)$/))
    .filter((entry) => entry && Number(entry[1]) > 1 &&
      ((entry[2].startsWith(holder + ' ') && entry[2].includes(' -sessions-dir ' + home + '/sessions ')) ||
        entry[2].startsWith(process.execPath + ' ' + fake + ' ')))
    .map((entry) => Number(entry[1]));

  async function dispose() {
    try {
      if (owner) {
        // The seeding connection may have expired during a packaged smoke.
        await owner.disconnect();
        const cleanupOwner = await openOwner();
        const fleet = await cleanupOwner.fleet();
        await Promise.allSettled(fleet.sessions.filter((session) => session.hostStatus !== ended).map((session) =>
          cleanupOwner.call('endSession', { session: session.ref, closePane: true, force: true })));
      }
    } finally {
      for (const stop of cleanup.reverse()) await stop();
      for (const pid of remaining()) {
        if (pid > 1 && remaining().includes(pid)) {
          try { process.kill(pid, 'SIGTERM'); } catch (error) { if (error.code !== 'ESRCH') throw error; }
        }
      }
      await until(() => remaining().length === 0, 'fixture holder and agent processes to exit', 6_000);
      const errors = await readFile(agentLog, 'utf8').catch((error) => {
        if (error.code !== 'ENOENT') throw error;
        return '';
      });
      if (errors) logs.push({ source: 'fixture agent', text: errors.trim() });
      await rm(root, { recursive: true, force: true });
    }
  }

  try {
    const dirs = Object.fromEntries([empty, active, 'solo', 'local-solo'].map((name) => [name, path.join(root, name)]));
    for (const dir of [home, env.HOME, env.SMOKE_AGENT_HISTORY, ...Object.values(dirs)]) await mkdir(dir, { mode: 0o700 });
    for (const name of [empty, active]) {
      cli('/usr/bin/git', ['-C', dirs[name], 'init', '-q', '-b', 'main']);
      cli('/usr/bin/git', ['-C', dirs[name], 'remote', 'add', 'origin', 'https://example.com/smoke/' + name + '.git']);
    }
    const fixture = await readFile(path.join(__dirname, 'open-session-agent.cjs'), 'utf8');
    await writeFile(fake, '#!' + process.execPath + '\n' + fixture, { mode: 0o700 });
    await writeFile(path.join(home, 'config.toml'), [
      'auto_update = false', 'herdr_socket = ' + JSON.stringify(env.HERDR_SOCKET_PATH),
      'herdr_path = ' + JSON.stringify(path.join(root, 'no-herdr')),
      '[policy]', 'allowed_dirs = ' + JSON.stringify([root]), 'disable_port_forward = true',
      '[avatars]', 'pick_emoji = false', 'repo_avatars = false', '[digest]', 'enabled = false',
      '[runtime]', 'enabled = true', '[[runtime.launchers]]', 'name = "' + launcher + '"',
      'agent = "agy"', 'command = ' + JSON.stringify([fake, 'acp']),
      ...(echoPlugin ? ['[[plugins]]', 'name = "echo"', 'command = ' + JSON.stringify([echoPlugin])] : []), '',
    ].join('\n'), { mode: 0o600 });

    const fireConfig = (listen, address) => [
      'name = ' + JSON.stringify(spaceName), 'listen = ' + JSON.stringify(listen),
      ...(address ? ['url = ' + JSON.stringify(address)] : []),
      'data_dir = ' + JSON.stringify(data), '[tls]', 'mode = "self"', 'domains = ["127.0.0.1"]',
      '[update]', 'check = false', '',
    ].join('\n');
    await writeFile(config, fireConfig('127.0.0.1:0'), { mode: 0o600 });
    const runHub = () => start('Firelink', firelink, ['serve', '-config', config]);
    const listener = (hub) => until(() => hub.check().match(/msg="firelink serving"[^\n]*\blisten=(127\.0\.0\.1:\d+)/u)?.[1],
      'loopback Firelink listener');
    const first = runHub();
    const listen = await listener(first);
    const address = 'https://' + listen;
    await writeFile(config, fireConfig(listen, address), { mode: 0o600 });
    const kindle = (type, name) => cli(firelink, ['kindle', '-config', config, type, name]);
    const machine = kindle('machine', 'my-mac').match(/bonfire kindle -pin (sha256:[a-f0-9]{64}) ['"]?(https:\/\/127\.0\.0\.1:\d+)['"]? ['"]?([A-Za-z0-9-]+)/u);
    assert.equal(machine?.[2], address, 'expected a pinned loopback machine invitation');
    cli(bonfire, ['kindle', '-pin', machine[1], address, machine[3]]);
    const { machine_id: machineId } = JSON.parse(await readFile(path.join(home, 'credentials.json'), 'utf8'));
    assert.ok(machineId);
    await first.stop();
    seedEmptyProject(path.join(data, 'hub.db'), wire, machineId, dirs[empty]);
    await listener(runHub());

    const invite = (name) => {
      const url = new URL(kindle('device', name).match(/bonfire:\/\/kindle\?[^\s]+/u)[0]);
      assert.equal(url.searchParams.get('hub'), address);
      return { address, code: url.searchParams.get('code'), pin: url.searchParams.get('pin') };
    };
    const daemon = start('Daemon', bonfire, ['daemon']);
    await until(() => daemon.check().includes('connected to hub'), 'fixture daemon connection');
    const local = JSON.parse(cli(bonfire, ['status', '--json']));
    assert.equal(local.bonfire_home, home);
    assert.equal(local.machine_id, machineId);
    assert.ok(local.ipc_reachable, 'fixture daemon IPC is unavailable');
    openOwner = () => connectOwner(invite('Smoke owner'), wire, cleanup);
    owner = await openOwner();
    const waitFleet = (predicate, label) => until(async () => predicate(await owner.fleet()), label, 18_000);
    await waitFleet((fleet) => fleet.envs.some((env) => env.machineId === machineId && env.envId === envId), 'runtime environment');
    const project = await owner.call('addProject', { machineId, envId, dir: dirs[active] });
    await owner.call('askKeeper', { projectId: project.id, machineId, envId, cwd: dirs[active], text: 'Smoke seed Keeper' });
    const seeded = await waitFleet((fleet) =>
      ['smith', 'leader', 'worker'].every((name) => fleet.sessions.some((session) =>
        session.role === role[name] && session.hostStatus !== ended && session.workspaceName === active && session.lastTurnEndedAtMs > 0n)) && fleet,
    'seeded Keeper, Leader and Worker to finish their first turns');
    assert.ok(seeded.projects.some((project) => project.name === active));
    assert.ok(seeded.projects.some((project) => project.id === empty));
    assert.ok(!seeded.sessions.some((session) => session.projectId === empty));
    const smith = seeded.sessions.find((session) => session.role === role.smith);
    return {
      dispose, dirs, env, logs, machineId, owner, profile, smith, waitFleet,
      releaseReply: () => writeFile(replyGate, '', { mode: 0o600 }),
      desktopInvite: invite('Smoke desktop'),
      inviteDesktop: () => invite('Smoke desktop'),
      publish: (dist) => cli(firelink, ['release', '-config', config, dist]),
      releaseDir: path.join(data, 'releases'),
    };
  } catch (error) {
    try { await dispose(); } catch (cleanupError) { logs.push({ source: 'cleanup', text: cleanupError.message }); }
    error.rigLog = logs.filter(({ source, text }) => /fixture agent|cleanup/.test(source) || /level=(ERROR|WARN)/.test(text));
    throw error;
  }
}

module.exports = { active, createRig, empty, ended, launcher, role, until };
