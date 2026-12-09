const assert = require('node:assert/strict');
const { execFile } = require('node:child_process');
const { randomUUID } = require('node:crypto');
const { appendFileSync, readFileSync } = require('node:fs');
const { stat } = require('node:fs/promises');
const path = require('node:path');
const { createInterface } = require('node:readline');
const { setTimeout: pause } = require('node:timers/promises');

async function waitForReplyGate() {
  const deadline = Date.now() + 20_000;
  while (Date.now() < deadline) {
    try {
      await stat(process.env.SMOKE_AGENT_REPLY_GATE);
      return;
    } catch (error) {
      if (error.code !== 'ENOENT') throw error;
    }
    await pause(50);
  }
  throw new Error('Timed out waiting for the smoke to release agent output');
}

// A minimal Antigravity ACP fixture. It echoes literal text and only executes
// the fixed Bonfire CLI calls below, using the disposable session's own IPC.
if (process.argv.includes('--version')) {
  console.log('1.5.16');
} else {
  let sessionId;
  const send = (body) => console.log(JSON.stringify({ jsonrpc: '2.0', ...body }));
  const update = (sessionUpdate, text) => send({
    method: 'session/update', params: { sessionId, update: { sessionUpdate, content: { type: 'text', text } } },
  });
  const transcript = () => {
    assert.match(sessionId, /^[a-f0-9-]{36}$/u);
    return path.join(process.env.SMOKE_AGENT_HISTORY, sessionId + '.jsonl');
  };
  const replay = () => {
    let history;
    try { history = readFileSync(transcript(), 'utf8'); }
    catch (error) { if (error.code === 'ENOENT') return; throw error; }
    for (const line of history.trimEnd().split('\n')) {
      const { user, assistant } = JSON.parse(line);
      update('user_message_chunk', user);
      update('agent_message_chunk', assistant);
    }
  };
  const bonfire = (args) => execFile(process.env.SMOKE_BONFIRE, args, { timeout: 40_000 }, (error) => {
    if (error) appendFileSync(process.env.SMOKE_AGENT_LOG, args.slice(0, 2).join(' ') + ': ' + error.message + '\n');
  });
  const lines = createInterface({ input: process.stdin });
  lines.on('line', (line) => {
    const { id, method, params } = JSON.parse(line);
    const reply = (result) => send({ id, result });
    switch (method) {
      case 'initialize':
        reply({
          protocolVersion: 1,
          agentInfo: { name: 'Smoke agent', version: '1.5.16' },
          agentCapabilities: {
            loadSession: true,
            sessionCapabilities: { load: {}, resume: {}, close: {} },
            _meta: { antigravity: { systemPrompt: { append: true } } },
          },
        });
        break;
      case 'session/new':
        sessionId = randomUUID();
        reply({ sessionId });
        break;
      case 'session/load':
      case 'session/resume':
        sessionId = params.sessionId;
        replay();
        reply({ sessionId });
        break;
      case 'session/prompt': {
        const message = params.prompt.filter((part) => part.type === 'text').map((part) => part.text).join('\n');
        const literal = message.split('\n').find((part) => part.startsWith('Smoke '));
        const answer = 'Echo: ' + (literal || 'fixture prompt');
        const finish = () => {
          appendFileSync(transcript(), JSON.stringify({ user: message, assistant: answer }) + '\n', { mode: 0o600 });
          update('agent_message_chunk', answer);
          reply({ stopReason: 'end_turn' });
        };
        if (literal && literal === process.env.SMOKE_AGENT_HOLD_REPLY_FOR) {
          void waitForReplyGate().then(finish).catch((error) => send({ id, error: { code: -32000, message: error.message } }));
          break;
        }
        finish();
        if (literal === 'Smoke seed Keeper') {
          bonfire(['team', 'spawn', '-role', 'leader', '-title', 'Smoke Leader', 'Smoke seed Leader']);
        }
        if (literal === 'Smoke seed Leader') {
          bonfire(['team', 'spawn', '-role', 'worker', '-title', 'Smoke Worker', 'Smoke seed Worker']);
        }
        if (message.includes('Smoke draft handoff')) {
          bonfire(['handoff', 'sample-empty', 'Smoke confirmed handoff']);
        }
        break;
      }
      case 'session/close':
        reply({});
        lines.close();
        process.stdin.destroy();
        break;
      default:
        if (id !== undefined) send({ id, error: { code: -32601, message: 'Unsupported fixture method: ' + method } });
    }
  });
}
