const assert = require('node:assert/strict');
const test = require('node:test');
const { notificationState, notificationDetails, waitingBadge } = require('../src/notifications.cjs');

test('readiness needs a live, opted-in, unlocked window; focus is reported separately', () => {
  const ready = { online: true, enabled: true, supported: true, visible: true };
  assert.deepEqual(notificationState(ready), { unlocked: true, ready: true, foreground: false });
  assert.deepEqual(notificationState({ ...ready, focused: true }), { unlocked: true, ready: true, foreground: true });
  for (const change of [{ enabled: false }, { supported: false }, { visible: false }, { minimized: true }, { quitting: true }]) {
    assert.deepEqual(notificationState({ ...ready, ...change }), { unlocked: true, ready: false, foreground: false });
  }
  for (const change of [{ locked: true }, { sleeping: true }]) {
    assert.deepEqual(notificationState({ ...ready, ...change }), { unlocked: false, ready: false, foreground: false });
  }
  assert.equal(notificationState({ ...ready, online: false }), undefined);
});

test('notification uses the connected space and opens the session without actions', () => {
  const space = { id: 'work', label: '工作' };
  const card = { kind: 'needs_you', title: '会话', text: '问题', session: { machineId: 'm1', envId: 'native', sessionId: 'codex:a' } };
  assert.deepEqual(notificationDetails(space, card), {
    options: { title: '工作 · 会话', body: '问题' }, url: 'bonfire://warp/work/m1/native/codex%3Aa',
  });
  assert.equal(notificationDetails(space, { ...card, kind: 'dismiss' }), undefined);
  assert.equal(notificationDetails(space, { ...card, session: { ...card.session, sessionId: '../other' } }), undefined);
  assert.deepEqual(notificationDetails(space, { ...card, kind: 'turn_done', text: '' }).options,
    { title: '工作 · 会话', body: '有新进展' });
});

test('a space badge uses current, relayed, or last known waiting counts', () => {
  assert.deepEqual(waitingBadge(true, 1, [{ waiting: 5 }]), { count: 1, status: '已连接 · 1 件要你回答' });
  assert.deepEqual(waitingBadge(false, 1, [{ waiting: 2 }]), { count: 2, status: '未连接 · 2 件要你回答' });
  assert.deepEqual(waitingBadge(false, 1, [{ waiting: 0 }]), { count: 0, status: '未连接' });
  assert.deepEqual(waitingBadge(false, 1, []), { count: 1, status: '未连接 · 上次 1 件要你回答' });
});
