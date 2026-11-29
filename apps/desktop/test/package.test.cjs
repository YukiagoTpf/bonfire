const assert = require('node:assert/strict');
const test = require('node:test');
const { build } = require('../package.json');

test('the Windows installer looks for the desktop executable when closing an older instance', () => {
  // NSIS finds and closes running apps by image name, ignoring case on Windows.
  assert.equal(build.win.executableName, 'BonfireDesktop');
});
