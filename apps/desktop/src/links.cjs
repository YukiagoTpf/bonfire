// Links the desktop app hands to the system: web pages and mail only. Everything
// else (file:, javascript:, data:, the app's own bonfire-app: scheme, other custom
// schemes) is refused. bonfire://warp links arrive from the OS, not from here.
const maxLength = 4096;

function externalURL(raw) {
  if (typeof raw !== 'string' || raw.length === 0 || raw.length > maxLength) return '';
  let url;
  try { url = new URL(raw); } catch { return ''; }
  if (url.protocol === 'mailto:') return url.pathname || url.search ? url.href : '';
  if (url.protocol !== 'http:' && url.protocol !== 'https:') return '';
  if (!url.hostname || url.username || url.password) return '';
  return url.href;
}

module.exports = { externalURL };
