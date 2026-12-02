const assert = require('node:assert/strict');
const test = require('node:test');
const { externalURL } = require('../src/links.cjs');

test('web and mail links go to the system browser', () => {
  for (const [raw, expected] of [
    ['https://example.com/a?b=1#c', 'https://example.com/a?b=1#c'],
    ['http://localhost:5173/', 'http://localhost:5173/'],
    ['http://127.0.0.1:8765/index.html', 'http://127.0.0.1:8765/index.html'],
    ['http://[::1]:3000/', 'http://[::1]:3000/'],
    ['HTTPS://Example.COM', 'https://example.com/'],
    ['https://example.com/a b', 'https://example.com/a%20b'],
    ['mailto:me@example.com?subject=hi', 'mailto:me@example.com?subject=hi'],
  ]) assert.equal(externalURL(raw), expected, raw);
});

test('everything else is refused', () => {
  for (const raw of [
    undefined, null, 42, {}, '', 'example.com', '/v1/blobs/x', '//example.com',
    'file:///etc/passwd', 'javascript:alert(1)', 'JaVaScRiPt:alert(1)', 'data:text/html,<b>x</b>',
    'vbscript:msgbox', 'blob:bonfire-app://ui/abc', 'bonfire-app://ui/index.html', 'bonfire://warp/a/b/c/d',
    'ms-settings:', 'smb://host/share', 'ftp://example.com/', 'chrome://settings', 'mailto:',
    'https://user:pass@example.com/', 'https://user@example.com/',
    `https://example.com/${'x'.repeat(4096)}`,
  ]) assert.equal(externalURL(raw), '', String(raw));
});
