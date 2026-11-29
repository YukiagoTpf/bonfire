const assert = require('node:assert/strict');
const test = require('node:test');
const { allowedAction, defaultSpace, parseStatus } = require('../src/local-daemon.cjs');

const status = (overrides) => ({ state: 'missing', bonfire_home: '/home/me/.bonfire', version: '', build: 0,
  installed: false, service_running: false, ipc_reachable: false, ...overrides });

test('shows only actions confirmed by native status and rejects conflicting evidence', () => {
  assert.equal(allowedAction(parseStatus(status())), 'install');
  assert.equal(allowedAction(parseStatus(status({ state: 'stopped', installed: true, version: 'installed' }))), 'start');
  for (const input of [status({ installed: true }), status({ ipc_reachable: true }), status({ service_running: true }),
    status({ finding: 'service_unknown' }), status({ state: 'stopped', installed: true }), { state: 'missing' }]) {
    assert.equal(allowedAction(parseStatus(input)), null);
  }
});

test('prefers the daemon’s exact paired space and retains a fallback when it is unpaired', () => {
  const spaces = { active: 'remote', spaces: [{ id: 'remote' }, { id: 'local' }] };
  assert.equal(defaultSpace(spaces, { hubId: 'local', machineId: 'machine' }), 'local');
  assert.equal(defaultSpace(spaces, { hubId: 'other', machineId: 'machine' }), 'remote');
  assert.equal(defaultSpace(spaces, { hubId: 'local', machineId: '' }), 'remote');
});
