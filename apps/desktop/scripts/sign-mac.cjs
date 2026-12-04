// Custom electron-builder sign hook for Developer ID builds (docs/desktop.md
// section 6). It runs electron-builder's own signer and changes one thing:
// the Go daemon and holder in Resources/daemon get no entitlements instead
// of the Electron helpers' JIT entitlement.
const path = require('node:path');

const daemonEntitlements = path.join(__dirname, '..', 'build', 'entitlements.mac.daemon.plist');

function isDaemonFile(app, file) {
  const relative = path.relative(path.join(app, 'Contents', 'Resources', 'daemon'), file);
  return relative !== '' && !relative.startsWith('..') && !path.isAbsolute(relative);
}

function withDaemonOptions(opts) {
  const optionsForFile = opts.optionsForFile;
  return {
    ...opts,
    optionsForFile: (file) => {
      const options = optionsForFile ? optionsForFile(file) : {};
      return isDaemonFile(opts.app, file) ? { ...options, entitlements: daemonEntitlements } : options;
    },
  };
}

module.exports = async function signMac(opts) {
  const { sign } = require('app-builder-lib/out/codeSign/macCodeSign');
  await sign(withDaemonOptions(opts));
};
module.exports.isDaemonFile = isDaemonFile;
module.exports.withDaemonOptions = withDaemonOptions;
