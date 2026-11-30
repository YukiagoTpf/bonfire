const assert = require('node:assert/strict');
const { createHash, generateKeyPairSync, sign } = require('node:crypto');
const fs = require('node:fs/promises');
const { tmpdir } = require('node:os');
const path = require('node:path');
const { Readable } = require('node:stream');
const test = require('node:test');
const { download, releaseKeys, updateSpace, verifyRelease } = require('../src/updater.cjs');

const mac = { name: 'desktop-darwin-arm64', file: 'desktop-darwin-arm64.zip' };
const win = { name: 'desktop-windows-amd64', file: 'desktop-windows-amd64.exe' };
const pkg = Buffer.from('desktop package');
const hash = (bytes) => createHash('sha256').update(bytes).digest('hex');
const releaseKey = generateKeyPairSync('ed25519');
const otherKey = generateKeyPairSync('ed25519');
const rawKey = (key) => Buffer.from(key.publicKey.export({ format: 'jwk' }).x, 'base64url').toString('base64');
const keys = releaseKeys([rawKey(otherKey), rawKey(releaseKey)].join(','));

function signed(platform, options = {}) {
  const build = options.build ?? 23;
  const version = '0.4.2';
  const commit = 'abc1234';
  const sha = hash(pkg);
  const manifest = Buffer.from(JSON.stringify({ version: 'dist-23', desktop_version: version, build, commit }));
  const lines = `${sha.toUpperCase()} *${options.file ?? platform.file}\n${hash(manifest)}  dist.json\n`;
  const sums = Buffer.from(lines + (options.duplicate ? lines : ''));
  return { platform: platform.name, build, version, commit, size: pkg.length, sha256: sha,
    sums: sums.toString('base64'), dist_manifest: manifest.toString('base64'),
    sums_sig: sign(null, sums, options.key ?? releaseKey.privateKey).toString('base64') };
}

test('selects the paired local daemon space or the first paired space', () => {
  const first = { id: 'first' };
  const local = { id: 'local' };
  const records = [first, local];
  const spaces = { records, active: local.id, find: (id) => records.find((space) => space.id === id) };
  assert.equal(updateSpace(spaces, { hubId: local.id }), local);
  assert.equal(updateSpace(spaces, { hubId: 'unpaired' }), first);
  assert.equal(updateSpace(spaces, {}), first);
});

test('accepts both platforms using signed build, regardless of semver order', () => {
  for (const platform of [mac, win]) {
    const meta = signed(platform);
    assert.deepEqual(verifyRelease(meta, platform, 22, keys),
      { build: 23, version: '0.4.2', size: pkg.length, hash: hash(pkg) });
    assert.equal(verifyRelease(meta, platform, 23, keys), null);
    assert.equal(verifyRelease(meta, platform, 24, keys), null);
  }
});

test('rejects unsigned, mismatched and relabeled desktop updates', () => {
  const meta = signed(win);
  assert.throws(() => verifyRelease({ ...meta, sums_sig: '' }, win, 22, keys), /incomplete/);
  assert.throws(() => verifyRelease(signed(win, { key: otherKey.privateKey }), win, 22, releaseKeys(rawKey(releaseKey))),
    /signature/);
  assert.throws(() => verifyRelease(signed(win, { file: mac.file }), win, 22, keys), /SHA256SUMS/);
  assert.throws(() => verifyRelease(signed(win, { duplicate: true }), win, 22, keys), /SHA256SUMS/);
  assert.throws(() => verifyRelease({ ...meta, sha256: hash('other package') }, win, 22, keys), /SHA256SUMS/);
  assert.throws(() => verifyRelease({ ...meta, build: 25 }, win, 24, keys), /dist.json/);
  assert.throws(() => verifyRelease({ ...meta, version: '0.4.3' }, win, 22, keys), /dist.json/);
  assert.throws(() => verifyRelease({ ...meta, dist_manifest: signed(win, { build: 25 }).dist_manifest },
    win, 22, keys), /SHA256SUMS/);
});

test('streams verified downloads into user data and deletes corrupt or truncated files', async (t) => {
  const root = await fs.mkdtemp(path.join(tmpdir(), 'bonfire-update-test-'));
  t.after(() => fs.rm(root, { recursive: true, force: true }));
  const release = verifyRelease(signed(mac), mac, 22, keys);
  const get = (bytes, statusCode = 200) => async (resource) => {
    assert.equal(resource, '/v1/app/desktop-darwin-arm64/23/package');
    return Object.assign(Readable.from([bytes]), { statusCode });
  };
  const signal = new AbortController().signal;
  const good = await download(get(pkg), mac, release, root, signal);
  assert.equal(path.dirname(good.dir), root);
  assert.deepEqual(await fs.readFile(good.file), pkg);
  await assert.rejects(download(get(Buffer.alloc(pkg.length)), mac, release, root, signal), /SHA-256 mismatch/);
  await assert.rejects(download(get(pkg.subarray(1)), mac, release, root, signal), /size or SHA-256/);
  await assert.rejects(download(get(Buffer.concat([pkg, pkg])), mac, release, root, signal), /exceeds/);
  await assert.rejects(download(get(pkg, 404), mac, release, root, signal), /returned 404/);
  assert.deepEqual(await fs.readdir(root), [path.basename(good.dir)]);
});
