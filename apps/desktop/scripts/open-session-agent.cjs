const { execFile } = require('node:child_process');
const { randomUUID } = require('node:crypto');
const { appendFileSync } = require('node:fs');
const { createInterface } = require('node:readline');

// A minimal Antigravity ACP fixture. It echoes literal text and only executes
// the fixed Bonfire CLI calls below, using the disposable session's own IPC.
if (process.argv.includes('--version')) {
  console.log('1.5.16');
} else {
  let sessionId;
  const send = (body) => console.log(JSON.stringify({ jsonrpc: '2.0', ...body }));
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
      case 'session/load':
      case 'session/resume':
        sessionId = params.sessionId || randomUUID();
        reply({ sessionId });
        break;
      case 'session/prompt': {
        const message = params.prompt.filter((part) => part.type === 'text').map((part) => part.text).join('\n');
        const literal = message.split('\n').find((part) => part.startsWith('Smoke '));
        send({
          method: 'session/update',
          params: { sessionId, update: { sessionUpdate: 'agent_message_chunk',
            content: { type: 'text', text: 'Echo: ' + (literal || 'fixture prompt') } } },
        });
        reply({ stopReason: 'end_turn' });
        if (literal === 'Smoke seed Smith') {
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
