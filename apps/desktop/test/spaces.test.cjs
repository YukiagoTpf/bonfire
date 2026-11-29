const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const { Spaces } = require('../src/spaces.cjs');

const storage = {
  isAsyncEncryptionAvailable: async () => true,
  encryptStringAsync: async (token) => Buffer.from(`sealed:${token.split('').reverse().join('')}`),
  decryptStringAsync: async (bytes) => ({
    result: bytes.toString().slice(7).split('').reverse().join(''), shouldReEncrypt: false,
  }),
};
const sample = (id) => ({
  id, label: `Firelink ${id}`, origin: `https://${id}.example.com`, role: 'owner',
  deviceId: `d-${id}`, pin: '', token: `fixture-token-${id}`,
});

test('keeps hub spaces and tokens independent across restart, switching and removal', async (t) => {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), 'bonfire-spaces-'));
  t.after(() => fs.rm(root, { recursive: true, force: true }));
  const spaces = new Spaces(root, storage);
  await spaces.load();
  await Promise.all([spaces.add(sample('first')), spaces.add(sample('second'))]);
  await spaces.activate('first');
  const disk = await fs.readFile(path.join(root, 'spaces.json'), 'utf8');
  assert.doesNotMatch(disk, /fixture-token/);
  const reopened = new Spaces(root, storage);
  await reopened.load();
  assert.equal(reopened.active, 'first');
  assert.equal(await reopened.token(reopened.find('second')), sample('second').token);
  assert.deepEqual(reopened.view().spaces.map((space) => space.id), ['first', 'second']);
  assert.doesNotMatch(JSON.stringify(reopened.view()), /sealed|fixture-token/);
  await reopened.forget('first');
  assert.equal(reopened.active, 'second');
  assert.equal(await reopened.token(reopened.find('second')), sample('second').token);
});

test('rejects unavailable system storage before pairing', async (t) => {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), 'bonfire-spaces-'));
  t.after(() => fs.rm(root, { recursive: true, force: true }));
  const spaces = new Spaces(root, { ...storage, isAsyncEncryptionAvailable: async () => false });
  await assert.rejects(spaces.ready(), /系统凭据存储不可用/);
});

test('a stale window cannot remove credentials after the same hub is paired again', async (t) => {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), 'bonfire-spaces-'));
  t.after(() => fs.rm(root, { recursive: true, force: true }));
  const spaces = new Spaces(root, storage);
  await spaces.add(sample('same'));
  const old = spaces.find('same');
  const replacement = { ...sample('same'), token: 'replacement-token' };
  await Promise.all([spaces.add(replacement), spaces.forget('same', old)]);
  assert.equal(await spaces.token(spaces.find('same')), replacement.token);
});

test('desktop notification preference defaults to phone and belongs to one pairing', async (t) => {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), 'bonfire-notify-spaces-'));
  t.after(() => fs.rm(root, { recursive: true, force: true }));
  const spaces = new Spaces(root, storage);
  await spaces.add(sample('personal'));
  await spaces.add(sample('work'));
  assert.deepEqual(spaces.desktopNotify, []);
  await spaces.setDesktopNotify(spaces.find('work'), true);
  await spaces.activate('personal');
  const reopened = new Spaces(root, storage);
  await reopened.load();
  assert.deepEqual(reopened.desktopNotify, ['work']);
  const replaced = reopened.find('work');
  await reopened.add(sample('work'));
  await reopened.setDesktopNotify(replaced, true);
  assert.deepEqual(reopened.desktopNotify, []);
});
