const assert = require('node:assert/strict');
const { mkdir, realpath, writeFile } = require('node:fs/promises');
const { homedir, hostname } = require('node:os');
const path = require('node:path');
const { setTimeout: pause } = require('node:timers/promises');
const { _electron } = require('../../web/node_modules/playwright');
const { expect } = require('../../web/node_modules/@playwright/test');
const { active, createRig, empty, ended, launcher, role, until } = require('./open-session-rig.cjs');

const desktop = path.resolve(__dirname, '..');
const title = 'Bonfire.app/Contents/MacOS/Bonfire';
const binary = path.resolve(process.argv[2] ?? path.join(desktop, 'release/mac-arm64', title));
const firelink = path.resolve(process.argv[3] ?? path.join(desktop, '.cache/test/firelink'));
const shots = path.resolve(process.argv[4] ?? path.join(desktop, '.cache/test/open-session-shots'));
const timeout = 5_000;
const visible = (locator) => expect(locator).toBeVisible({ timeout });
const selection = (locator) => expect(locator).toHaveAttribute('aria-selected', 'true', { timeout });
const exact = (name) => ({ name, exact: true });
const privateValues = [homedir(), '/Users/' + path.basename(homedir()), hostname()].filter((s) => s.length > 3);
const redact = (value) => privateValues.reduce((text, secret) => text.replaceAll(secret, '[redacted]'), String(value))
  .replace(/(sha256:)[a-f0-9]{64}/gi, '$1[redacted]')
  .replace(/(bonfire kindle -pin \S+ https:\/\/127\.0\.0\.1:\d+ )\S+/g, '$1[redacted]');

class Missing extends Error {}

function controls(page) {
  return {
    button: (name) => page.getByRole('button', typeof name === 'string' ? exact(name) : { name }),
    dialog: (name) => page.getByRole('dialog', exact(name)),
    tab: (name) => page.getByRole('tab', typeof name === 'string' ? exact(name) : { name }),
  };
}

async function entry(locator, description) {
  try { await locator.waitFor({ state: 'visible', timeout: 1_500 }); } catch (error) {
    if (error.name !== 'TimeoutError') throw error;
    throw new Missing(description);
  }
  await locator.click();
}

async function typeLine(field, text) {
  await field.fill(text);
  await field.press('Enter');
}

async function exercise(page, rig, wide, step, shot) {
  const { button, dialog, tab } = controls(page);
  const nav = page.getByRole('navigation', { name: 'Fire Keeper、项目和设置' });
  const tree = page.getByRole('complementary', { name: 'Smith 和 Leader' });
  const pane = wide ? page.locator('[data-pane][data-focused]') : page.getByRole('main');
  const fireTab = tab(/^Fire Keeper/);
  const showFire = async () => {
    if (wide) await nav.getByRole('button', exact('Fire Keeper')).click();
    else if (await fireTab.getAttribute('aria-selected') !== 'true') await fireTab.click();
  };
  const showAgents = () => tab(/^Agents/).click();
  const workspace = (project) => page.getByRole('tablist', exact(project + ' 的标签页'));
  const smithTab = (project) => workspace(project).getByRole('tab', { name: /Smith/ });
  const selectProject = async (project) => {
    if (wide) {
      await nav.getByRole('button', { name: new RegExp('^' + project + '(，|$)') }).click();
      await workspace(project).getByRole('tab', { name: new RegExp('^' + project + ' 项目页') }).click();
    } else {
      await showFire();
      await fireTab.click();
      await button(new RegExp('^项目 ' + project + '(，|$)')).click();
    }
    await visible(button(project + ' 的更多操作'));
  };
  const dispatch = dialog('派活');
  const dispatchLine = (scope, project) => scope.getByRole('textbox', exact('派活给 ' + project + ' Smith'));
  const stripDispatch = (project) => button('派活：开一个 ' + project + ' Smith');
  const menuDispatch = async (project, name) => {
    await button(project + ' 的更多操作').click();
    const menu = page.getByRole('menu');
    await visible(menu);
    await shot(name + '-open');
    try {
      await entry(menu.getByRole('menuitem', exact('派活给 ' + project + ' Smith')), 'Project menu has no 派活 action');
    } catch (error) {
      if (await menu.isVisible()) await closeOverlay(menu);
      throw error;
    }
    await visible(dispatchLine(dispatch, project));
  };
  const closeOverlay = async (locator) => {
    await page.keyboard.press('Escape');
    await expect(locator).toBeHidden({ timeout });
  };
  const awaitSmith = (project, prompt) => rig.waitFleet((fleet) => fleet.sessions.find((session) =>
    session.role === role.smith && session.workspaceName === project && session.hostStatus !== ended &&
    (!prompt || session.lastText.includes(prompt))), project + ' Smith in the hub fleet');
  const smithMessage = 'Smoke Smith message';

  await step('01-fire-keeper', async () => {
    await showFire();
    await visible(button('开一个 Fire Keeper'));
    await shot('01-fire-keeper-entry');
    await button('开一个 Fire Keeper').click();
    await visible(button('开启 Fire Keeper'));
    await button('开启 Fire Keeper').click();
    await rig.waitFleet((fleet) => fleet.sessions.some((session) =>
      session.role === role.fireKeeper && session.hostStatus !== ended), 'running Fire Keeper');
    await visible(page.locator('textarea:visible').first());
    return 'Opened Fire Keeper and started its runtime chat';
  });

  await step('02-project-menu', async () => {
    await selectProject(empty);
    await menuDispatch(empty, '02-project-menu');
    if (wide) {
      await shot('02-project-menu-dialog');
      await closeOverlay(dispatch);
    }
    else {
      const prompt = 'Smoke start from project menu';
      await typeLine(dispatchLine(dispatch, empty), prompt);
      const sentNotice = dispatch.getByText('已发给 ' + empty + ' Smith', { exact: true });
      const opened = pane.getByText('Echo: ' + prompt, { exact: true });
      await expect(sentNotice.or(opened).first()).toBeVisible({ timeout: 15_000 });
      await awaitSmith(empty, prompt);
      if (await dispatch.isVisible()) {
        await shot('02-project-menu-sent');
        await closeOverlay(dispatch);
        return 'Started Smith and kept the dispatch sheet open';
      }
      await visible(opened);
      return 'Started Smith and opened its conversation';
    }
    return 'Project menu reaches the dispatch dialog for this project';
  });

  if (wide) {
    await step('02-tab-strip', async () => {
      await selectProject(empty);
      await entry(stripDispatch(empty), 'Tab strip has no 派活 action');
      await visible(dispatchLine(dispatch, empty));
      await shot('02-tab-strip-dialog');
      await closeOverlay(dispatch);
      return 'Tab-strip 派活 opens the project dispatch dialog';
    });
    await step('02-command-palette', async () => {
      await page.keyboard.press('Meta+k');
      const jump = dialog('跳到');
      await visible(jump);
      await jump.getByRole('textbox').fill(empty);
      await visible(jump.getByText(new RegExp(empty)).first());
      const actions = await jump.getByText(/派活|开一个/).count();
      await shot('02-command-palette-open');
      await closeOverlay(jump);
      return { status: actions ? 'works' : 'missing', detail: actions ? 'Palette lists a dispatch action' : 'Palette finds the project and project page. No dispatch action' };
    }, false);
    await step('02-smith-tab', async () => {
      await selectProject(empty);
      await entry(smithTab(empty), 'Never-used project has no Smith tab');
      const line = dispatchLine(page, empty);
      if (!await line.isVisible()) throw new Missing('Smith tab has no inline 派活 field');
      await shot('02-smith-tab-entry');
      const prompt = 'Smoke start from Smith tab';
      await typeLine(line, prompt);
      await awaitSmith(empty, prompt);
      await visible(pane.getByText('Echo: ' + prompt, { exact: true }));
      await visible(pane.locator('textarea'));
      return 'Inline 派活 started Smith, delivered the line and opened its conversation';
    });
  } else {
    await step('02-agents-dispatch', async () => {
      await showAgents();
      await button('派活给一个 Smith').click();
      await dispatch.getByRole('tab', exact(empty)).click();
      await visible(dispatchLine(dispatch, empty));
      await shot('02-agents-dispatch-dialog');
      await closeOverlay(dispatch);
      return 'Agents toolbar opens a dispatch dialog and allows selecting the project';
    });
  }

  await step('02-fire-keeper-handoff', async () => {
    const hadSmith = (await rig.owner.fleet()).sessions.some((session) =>
      session.role === role.smith && session.workspaceName === empty && session.hostStatus !== ended);
    await showFire();
    await typeLine(page.locator('textarea:visible').first(), 'Smoke draft handoff');
    const confirm = button('发给 ' + empty + ' Smith');
    await visible(confirm);
    await shot('02-fire-keeper-handoff-draft');
    await confirm.click();
    const delivered = button(/^已交给 sample-empty Smith/);
    await visible(delivered);
    await awaitSmith(empty);
    await shot('02-fire-keeper-handoff-confirmed');
    await delivered.click();
    await visible(pane.getByText(/Smoke confirmed handoff/).first());
    return hadSmith ? 'Confirmed card sent to existing Smith' : 'Confirmed card started the missing Smith and delivered the line';
  });

  await step('03-running-smith', async () => {
    if (wide) {
      await selectProject(active);
      await smithTab(active).click();
      await selection(smithTab(active));
    } else {
      await showAgents();
      await tree.getByRole('button', { name: /^sample-active Smith/ }).click();
    }
    await visible(pane.getByText('Echo: Smoke seed Smith', { exact: true }));
    return 'Opened the seeded Smith conversation';
  });
  await step('03-send-smith', async () => {
    await typeLine(pane.locator('textarea'), smithMessage);
    await awaitSmith(active, smithMessage);
    await visible(pane.getByText('Echo: ' + smithMessage, { exact: true }));
    return 'Smith displayed the fake agent reply to the desktop message';
  });
  await step('03-leader', async () => {
    const board = wide ? page.getByRole('region', exact(active + ' 的 Leader')) : tree;
    await board.getByRole('button', { name: /^Smoke Leader/ }).click();
    if (wide) await selection(workspace(active).getByRole('tab', { name: /^Smoke Leader/ }));
    await visible(pane.getByText('Echo: Smoke seed Leader', { exact: true }));
    return wide ? 'Leader board opened the Leader tab' : 'Agents tree opened the Leader in the detail pane';
  });
  await step('03-worker', async () => {
    const worker = button(/^Worker Smoke Worker/);
    if (wide) {
      await entry(worker, 'Seeded Worker absent from the Leader worker strip');
      const split = page.getByRole('region', exact('Worker Smoke Worker，只读'));
      await visible(split.getByText('Echo: Smoke seed Worker', { exact: true }));
      return 'Worker opened in a read-only split beside Leader';
    }
    if (!await worker.isVisible()) return { status: 'missing', detail: 'Seeded Worker has no entry in the 1000 px Leader detail' };
    await worker.click();
    await visible(pane.getByText('Echo: Smoke seed Worker', { exact: true }));
    return 'Opened the seeded Worker';
  }, wide);

  await step('04-ended-smith-history', async () => {
    await rig.owner.call('endSession', { session: rig.smith.ref, closePane: true });
    await rig.waitFleet((fleet) => fleet.sessions.some((s) =>
      s.ref.sessionId === rig.smith.ref.sessionId && s.hostStatus === ended), 'hub to mark the seeded Smith ended');
    await selectProject(active);
    const history = button(/^已完成 \d+ 个$/);
    await history.click();
    const oldSmith = button('已结束会话 ' + active + ' Smith');
    await visible(oldSmith);
    await shot('04-ended-smith-history-entry');
    await oldSmith.click();
    const transcript = pane.getByText('Echo: ' + smithMessage, { exact: true });
    const emptyState = pane.getByText(active + ' 还没有 Smith', { exact: true });
    await visible(transcript.or(emptyState));
    if (await emptyState.isVisible()) throw new Error('Ended Smith opened the empty state: ' + await emptyState.innerText());
    await visible(pane.getByRole('button', exact('恢复会话')));
    if (wide) await selection(smithTab(active));
    return 'Ended Smith reopened its last conversation with 恢复会话';
  });

  await step('04-start-replacement', async () => {
    if (wide) await entry(stripDispatch(active), 'No tab-strip dispatch for this ended Smith');
    else {
      await selectProject(active);
      await menuDispatch(active, '04-replacement-menu');
    }
    const prompt = 'Smoke replacement Smith';
    await typeLine(dispatchLine(dispatch, active), prompt);
    const replacement = await awaitSmith(active, prompt);
    assert.notEqual(replacement.ref.sessionId, rig.smith.ref.sessionId);
    if (await dispatch.isVisible()) await closeOverlay(dispatch);
    return 'Dispatch started a new Smith with a different session ID';
  });

  const solo = async (homePanel) => {
    if (homePanel) await button('本机').click();
    const form = dialog('新建会话');
    const scope = homePanel ? dialog('本机') : nav;
    await entry(scope.getByRole('button', exact('新建会话')), 'No 新建会话 entry in ' + (homePanel ? '本机' : 'the sidebar'));
    await visible(form.getByLabel('电脑与环境'));
    await until(async () => (await form.getByLabel('启动配置').inputValue()) === launcher, 'fixture launcher');
    const dir = rig.dirs[homePanel ? 'local-solo' : 'solo'];
    await form.getByRole('textbox', exact('工作目录')).fill(dir);
    await shot(homePanel ? '05-local-form' : '05-sidebar-form');
    await form.getByRole('button', exact('开启会话')).click();
    await rig.waitFleet((fleet) => fleet.sessions.some((session) =>
      session.role === role.solo && !session.projectId && session.cwd.endsWith(path.basename(dir))), 'new solo in fleet');
    await expect(form).toBeHidden({ timeout });
    await visible(pane.locator('textarea'));
    const prompt = homePanel ? 'Smoke local solo' : 'Smoke sidebar solo';
    await typeLine(pane.locator('textarea'), prompt);
    await visible(pane.getByText('Echo: ' + prompt, { exact: true }));
    if (wide) await visible(workspace('独行').getByRole('tab', { selected: true }));
    return wide ? 'Started a solo and opened its selected tab' : 'Started a solo and opened it in the Agents detail pane';
  };
  if (wide) await step('05-sidebar-solo', () => solo(false));
  await step('05-local-solo', () => solo(true));
}

async function run(width) {
  let instance, page, rig;
  const records = [];
  const logs = [];
  const widthLabel = String(width);
  const shot = async (name) => {
    const filename = widthLabel + '-' + name + '.png';
    const shown = await page.locator('body').innerText();
    assert.equal(shown, redact(shown), 'Refusing to save a screenshot containing a private path, host name or fingerprint');
    await page.screenshot({ path: path.join(shots, filename), animations: 'disabled', scale: 'css', maskColor: '#888888',
      mask: [page.getByRole('textbox', exact('工作目录')), page.getByRole('list', exact('项目位置'))], timeout });
    return filename;
  };
  async function step(name, action, required = true) {
    const start = logs.length;
    let result;
    try {
      const detail = await action();
      result = typeof detail === 'string' ? { status: 'works', detail } : detail;
    } catch (error) {
      const notices = await page.getByRole('alert').allTextContents().catch(() => []);
      result = { status: error instanceof Missing ? 'missing' : 'broken',
        detail: redact([error.message.replace(/\u001b\[[\d;]*m/g, '').split('Call log:')[0].trim(), ...notices.filter(Boolean)].join(' | ')) };
    }
    try { result.screenshot = await shot(name); } catch (error) {
      result = { status: 'broken', detail: result.detail + ' | Screenshot: ' + redact(error.message.split('\n\n')[0]) };
    }
    records.push({ width, step: name, required, ...result, diagnostics: logs.slice(start) });
    console.log(width, name, result.status, result.detail);
    if (required && result.status !== 'works') process.exitCode = 1;
  }
  try {
    rig = await createRig({ binary, firelink });
    await mkdir(rig.profile, { mode: 0o700 });
    const macProfile = rig.profile.replace(/^\/private\/tmp\//, '/tmp/');
    instance = await _electron.launch({ executablePath: binary, env: rig.env,
      args: ['--user-data-dir=' + macProfile, '--use-mock-keychain', '--no-proxy-server',
        '--remote-debugging-address=127.0.0.1', '--enable-logging=stderr'], timeout: 20_000 });
    const collect = (source, text) => logs.push({ source, text: redact(text) });
    instance.process().stderr?.on('data', (chunk) => collect('main stderr', chunk.toString().trim()));
    instance.on('console', (message) => {
      if (['warning', 'error'].includes(message.type())) collect('main console', message.text());
    });
    const login = await instance.firstWindow({ timeout: 10_000 });
    assert.equal(await realpath(await instance.evaluate(({ app }) => app.getPath('userData'))), rig.profile);
    // Real desktop pairing through its preload. Login UI already has its own smoke.
    const space = instance.waitForEvent('window', { timeout: 12_000 });
    await login.evaluate((invite) => window.bonfireDesktop.pair(invite), rig.desktopInvite);
    page = await space;
    page.on('console', (message) => {
      if (['warning', 'error'].includes(message.type())) collect('renderer console', message.text());
    });
    page.on('pageerror', (error) => collect('renderer exception', error.message));
    page.setDefaultTimeout(timeout);
    await page.emulateMedia({ colorScheme: 'light' });
    const frame = await instance.browserWindow(page);
    await frame.evaluate((win, size) => win.setSize(...size), [width, 900]);
    await page.waitForFunction((target) => window.innerWidth === target, width, { timeout });
    assert.deepEqual(await frame.evaluate((win) => win.getSize()), [width, 900]);
    const { button, tab } = controls(page);
    await visible(width >= 1100 ? page.getByRole('navigation', { name: 'Fire Keeper、项目和设置' }) : tab(/^Agents/));
    await visible(button('本机'));
    await exercise(page, rig, width >= 1100, step, shot);
  } catch (error) {
    const record = { width, step: 'setup', status: 'broken', detail: redact(error.message), required: true };
    records.push(record);
    console.error(width, 'setup', record.detail, (error.rigLog ?? []).map(({ text }) => redact(text)));
    process.exitCode = 1;
  } finally {
    try {
      if (instance) {
        const child = instance.process();
        const closed = await Promise.race([instance.close().then(() => true), pause(4_000, false, { ref: false })]);
        if (!closed && child.pid > 1 && child.exitCode === null && child.signalCode === null) {
          child.kill('SIGKILL');
        }
      }
    } finally {
      try { await rig?.dispose(); } catch (error) {
        records.push({ width, step: 'cleanup', status: 'broken', detail: redact(error.message), required: true });
        process.exitCode = 1;
      }
    }
  }
  return { width, records, diagnostics: logs,
    rigDiagnostics: (rig?.logs ?? []).filter(({ source, text }) => source === 'fixture agent' || /level=(ERROR|WARN)/.test(text))
      .map(({ source, text }) => ({ source, text: redact(text) })) };
}

async function main() {
  assert.equal(process.platform, 'darwin', 'run this smoke on macOS');
  await mkdir(shots, { recursive: true });
  const results = [];
  for (const width of [1440, 1000]) results.push(await run(width));
  await writeFile(path.join(shots, 'results.json'), JSON.stringify(results, null, 2) + '\n');
}

main().catch((error) => { console.error(redact(error.message)); process.exitCode = 1; });
