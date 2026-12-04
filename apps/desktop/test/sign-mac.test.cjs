const assert = require('node:assert/strict');
const path = require('node:path');
const test = require('node:test');
const { isDaemonFile, withDaemonOptions } = require('../scripts/sign-mac.cjs');

const app = '/tmp/release/mac-arm64/Bonfire.app';

test('only files under Resources/daemon count as the daemon', () => {
  assert.equal(isDaemonFile(app, `${app}/Contents/Resources/daemon/bonfire`), true);
  assert.equal(isDaemonFile(app, `${app}/Contents/Resources/daemon/bonfire-holder`), true);
  assert.equal(isDaemonFile(app, `${app}/Contents/Resources/daemon`), false);
  assert.equal(isDaemonFile(app, `${app}/Contents/Resources/daemonx/bonfire`), false);
  assert.equal(isDaemonFile(app, `${app}/Contents/MacOS/Bonfire`), false);
  assert.equal(isDaemonFile(app, `${app}/Contents/Frameworks/Bonfire Helper (Renderer).app`), false);
});

test('the daemon gets the empty entitlements, everything else keeps the builder options', () => {
  const builder = (file) => ({ entitlements: `jit:${path.basename(file)}`, hardenedRuntime: true });
  const opts = withDaemonOptions({ app, identity: 'X', optionsForFile: builder });
  assert.equal(opts.identity, 'X');
  const daemon = opts.optionsForFile(`${app}/Contents/Resources/daemon/bonfire`);
  assert.match(daemon.entitlements, /build[/\\]entitlements\.mac\.daemon\.plist$/);
  assert.equal(daemon.hardenedRuntime, true);
  assert.deepEqual(opts.optionsForFile(`${app}/Contents/MacOS/Bonfire`), { entitlements: 'jit:Bonfire', hardenedRuntime: true });
});
