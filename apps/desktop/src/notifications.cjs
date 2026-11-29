function notificationState({ online, enabled, supported, visible, minimized, focused, locked, sleeping, quitting }) {
  if (!online) return;
  const unlocked = !locked && !sleeping;
  const foreground = !!(unlocked && visible && !minimized && !quitting && focused);
  const ready = !!(unlocked && visible && !minimized && !quitting && enabled && supported);
  return { unlocked, ready, foreground };
}

function notificationDetails(space, { kind, session, title, text }) {
  const fallback = kind === 'needs_you' ? '有一件事要你回答' : kind === 'turn_done' ? '有新进展' : null;
  if (!fallback || !session) return;
  const parts = [space.id, session.machineId, session.envId, session.sessionId];
  if (parts.some((part) => typeof part !== 'string' || !part || part.length > 200 ||
      part === '.' || part === '..' || /[/\\\x00-\x1f\x7f]/.test(part))) return;
  return {
    options: { title: `${space.label || 'Firelink'} · ${title || fallback}`, body: text || fallback },
    url: 'bonfire://warp/' + parts.map(encodeURIComponent).join('/'),
  };
}

function waitingBadge(connected, waiting, relay) {
  let count = waiting;
  if (!connected && relay.length) count = Math.max(...relay.map((offer) => offer.waiting));
  const stale = !connected && relay.length === 0;
  const words = [connected ? '已连接' : '未连接'];
  if (count) words.push(`${stale ? '上次 ' : ''}${count} 件要你回答`);
  return { count, status: words.join(' · ') };
}

module.exports = { notificationState, notificationDetails, waitingBadge };
