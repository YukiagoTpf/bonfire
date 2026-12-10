// Included as the entry point of the two smoke archives only. Keep the
// normal app, updater and macOS relaunch helper intact.
const { app } = require('electron');
const fs = require('node:fs');
const path = require('node:path');
const { bonfireBuild, bonfireSmokeRoot } = require('../package.json');

const profile = process.argv.find((arg) => arg.startsWith('--user-data-dir='))?.slice('--user-data-dir='.length);
const home = profile && path.dirname(profile);
const executable = home && path.join(home, 'Applications', 'Bonfire.app', 'Contents', 'MacOS', 'Bonfire');
if (!home || path.dirname(home) !== bonfireSmokeRoot || path.basename(profile) !== 'profile' ||
    fs.realpathSync(profile) !== profile || fs.realpathSync(process.execPath) !== executable) {
  throw new Error('Start the smoke bundle from its fixture Applications directory with its original profile');
}

Object.assign(process.env, JSON.parse(fs.readFileSync(path.join(home, 'environment.json'), 'utf8')), { HOME: home });
app.setPath('home', home);
app.setPath('userData', profile);
app.setPath('sessionData', profile);
app.commandLine.appendSwitch('use-mock-keychain');
app.commandLine.appendSwitch('no-proxy-server');
app.commandLine.appendSwitch('remote-debugging-address', '127.0.0.1');
app.commandLine.appendSwitch('remote-debugging-port', '0');

const log = (event, detail) => fs.appendFileSync(path.join(home, 'events.ndjson'), JSON.stringify({
  pid: process.pid, build: Number(bonfireBuild), event, detail,
}) + '\n', { mode: 0o600 });
const warn = console.warn;
console.warn = (message, ...args) => {
  if (typeof message === 'string' && message.startsWith('[desktop update] ')) log('warning', message);
  warn(message, ...args);
};
log('start', { version: app.getVersion(), profile: app.getPath('userData'), executable: app.getPath('exe') });
app.on('browser-window-created', () => log('window'));
// Drive the same Electron quit handlers as Cmd+Q from the controlling script.
process.on('SIGTERM', () => app.quit());
require('../src/main.cjs');
