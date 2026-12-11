const fs = require('node:fs');
const path = require('node:path');
const { execFileSync } = require('node:child_process');

const input = path.resolve(__dirname, '../../web/dist-desktop');
const output = path.resolve(__dirname, '../resources/ui');
if (!fs.existsSync(path.join(input, 'desktop.html'))) {
  throw new Error('build the desktop renderer before packaging');
}
fs.rmSync(output, { recursive: true, force: true });
fs.cpSync(input, output, { recursive: true });
const icon = path.resolve(__dirname, '../../apple/Bonfire/Assets.xcassets/AppIcon.appiconset/AppIcon.png');
fs.copyFileSync(icon, path.join(output, 'icon.png'));
if (process.platform === 'darwin') {
  execFileSync('/usr/bin/sips', ['-z', '16', '16', icon, '--out', path.join(output, 'tray.png')], { stdio: 'ignore' });
} else {
  fs.copyFileSync(icon, path.join(output, 'tray.png'));
}
// macOS menu bar: monochrome template glyph that the system tints (ui-guidelines 8.15b).
// Copied for every build; main.cjs picks it only when running on macOS.
for (const name of ['trayTemplate.png', 'trayTemplate@2x.png']) {
  fs.copyFileSync(path.resolve(__dirname, '../build/tray', name), path.join(output, name));
}
