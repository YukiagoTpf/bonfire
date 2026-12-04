const assert = require('node:assert/strict');
const test = require('node:test');
const { build } = require('../package.json');

test('the Windows installer looks for the desktop executable when closing an older instance', () => {
  // NSIS finds and closes running apps by image name, ignoring case on Windows.
  assert.equal(build.win.executableName, 'BonfireDesktop');
});

test('macOS signing grants V8 JIT and nothing broader', () => {
  const { readFileSync } = require('node:fs');
  const path = require('node:path');
  const keys = (file) => [...readFileSync(path.join(__dirname, '..', file), 'utf8').matchAll(/<key>([^<]+)<\/key>/g)].map((m) => m[1]);
  assert.equal(build.mac.hardenedRuntime, true);
  assert.deepEqual(keys(build.mac.entitlements), ['com.apple.security.cs.allow-jit']);
  assert.deepEqual(keys(build.mac.entitlementsInherit), ['com.apple.security.cs.allow-jit']);
  assert.deepEqual(keys('build/entitlements.mac.daemon.plist'), []);
});
