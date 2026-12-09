const assert = require('node:assert/strict');
const { mkdir, realpath, writeFile } = require('node:fs/promises');
const { homedir, hostname } = require('node:os');
const path = require('node:path');
const { setTimeout: pause } = require('node:timers/promises');
const { _electron } = require('../../web/node_modules/playwright');
const { expect } = require('../../web/node_modules/@playwright/test');
const { active, createRig, empty, ended, launcher, role } = require('./open-session-rig.cjs');

const desktop = path.resolve(__dirname, '..');
const title = 'Bonfire.app/Contents/MacOS/Bonfire';
const binary = path.resolve(process.argv[2] ?? path.join(desktop, 'release/mac-arm64', title));
const firelink = path.resolve(process.argv[3] ?? path.join(desktop, '.cache/test/firelink'));
const shots = path.resolve(process.argv[4] ?? path.join(desktop, '.cache/test/open-session-shots'));
const timeout = 5_000;
const visible = (locator) => expect(locator).toBeVisible({ timeout });
const exact = (name) => ({ name, exact: true });
const privateValues = [homedir(), '/Users/' + path.basename(homedir()), hostname()].filter((s) => s.length > 3);
const redact = (value) => privateValues.reduce((text, secret) => text.replaceAll(secret, '[redacted]'), String(value))
  .replace(/(sha256:)[a-f0-9]{64}/gi, '$1[redacted]')
  .replace(/(bonfire kindle -pin \S+ https:\/\/127\.0\.0\.1:\d+ )\S+/g, '$1[redacted]');

const navigation = (page) => page.getByRole('navigation', exact('Fire Keeper、项目和设置'));

async function typeLine(field, text) {
  await field.fill(text);
  await field.press('Enter');
}

async function exercise(page, rig, step, shot) {
  const nav = navigation(page);
  const main = page.getByRole('main');
  const button = (name, scope = page) => scope.getByRole('button', typeof name === 'string' ? exact(name) : { name });
  const dialog = (name) => page.getByRole('dialog', exact(name));
  const composer = main.locator('textarea');
  const smithMessage = 'Smoke Keeper message';
  const reply = (prompt, scope = main) => scope.getByText('Echo: ' + prompt, { exact: true });
  const soloRow = ({ ref }) => nav.getByRole('list', { name: / 的独行会话$/u })
    .locator(`[data-tree-session="${ref.machineId}/${ref.envId}/${ref.sessionId}"]`);
  const fireKeeper = () => button('Fire Keeper', nav).click();
  const selectProject = async (project) => {
    const row = button(new RegExp('^' + project + '(，|$)'), nav);
    await row.click();
    await expect(row).toHaveAttribute('aria-current', 'page', { timeout });
    await visible(main.getByRole('heading', exact(project)));
  };
  const awaitSmith = (project, prompt, sessionId) => rig.waitFleet((fleet) => fleet.sessions.find((session) =>
    session.role === role.smith && session.workspaceName === project && session.hostStatus !== ended &&
    (!prompt || session.lastText.includes(prompt)) && (!sessionId || session.ref.sessionId === sessionId)),
  project + ' running Keeper in the hub fleet');
  const smithId = rig.smith.ref.sessionId;
  const endSmith = async () => {
    await rig.owner.call('endSession', { session: rig.smith.ref, closePane: true });
    await rig.waitFleet((fleet) => fleet.sessions.some((session) =>
      session.ref.sessionId === smithId && session.hostStatus === ended), 'hub to mark the original Keeper ended');
  };
  const dispatchSmith = async (project, prompt, name) => {
    const field = main.getByRole('textbox', { name: /^跟 Keeper 说要做什么/ });
    await visible(field);
    await field.fill(prompt);
    await shot(name + '-dispatch');
    await button('发给 Keeper，开一个新的', main).click();
    const smith = await awaitSmith(project, prompt);
    await expect(field).toBeHidden({ timeout });
    await visible(main.getByRole('heading', exact(project)));
    await visible(reply(prompt));
    await visible(composer);
    return smith;
  };

  await step('01-fire-keeper', async () => {
    await fireKeeper();
    await visible(button('开一个 Fire Keeper', main));
    await shot('01-fire-keeper-entry');
    await button('开一个 Fire Keeper', main).click();
    await button('开启 Fire Keeper').click();
    await rig.waitFleet((fleet) => fleet.sessions.some((session) =>
      session.role === role.fireKeeper && session.hostStatus !== ended), 'running Fire Keeper');
    await visible(composer);
    return 'Started Fire Keeper and opened its conversation';
  });

  await step('02-start-smith', async () => {
    assert.ok(!(await rig.owner.fleet()).sessions.some((session) => session.workspaceName === empty && session.role === role.smith));
    await selectProject(empty);
    await visible(main.getByText(empty + ' 还没有 Keeper', { exact: true }));
    await shot('02-no-smith');
    await dispatchSmith(empty, 'Smoke start from Keeper composer', '02-start-smith');
    await fireKeeper();
    await selectProject(empty);
    await visible(reply('Smoke start from Keeper composer'));
    return 'The project composer started Keeper and delivered the prompt; the project row reopened its conversation';
  });

  await step('02-fire-keeper-handoff', async () => {
    await fireKeeper();
    await typeLine(composer, 'Smoke draft handoff');
    const confirm = button('发给 ' + empty + ' Keeper', main);
    await visible(confirm);
    await shot('02-fire-keeper-handoff-draft');
    await confirm.click();
    const delivered = button(/^已交给 sample-empty Keeper/, main);
    await visible(delivered);
    await awaitSmith(empty);
    await shot('02-fire-keeper-handoff-confirmed');
    await delivered.click();
    await visible(main.getByText(/来自 Fire Keeper.*Smoke confirmed handoff/).first());
    return 'Confirmed handoff opened the receiving Keeper conversation';
  });

  await step('03-running-smith', async () => {
    await selectProject(active);
    await visible(reply('Smoke seed Keeper'));
    return 'The sidebar project opened its running Keeper';
  });
  await step('03-send-smith', async () => {
    await typeLine(composer, smithMessage);
    await awaitSmith(active, smithMessage, smithId);
    await visible(reply(smithMessage));
    return 'Keeper displayed the fixture agent reply to the desktop message';
  });
  await step('03-leader', async () => {
    const tasks = nav.getByRole('list', exact(active + ' 的任务'));
    if (!await tasks.isVisible()) await button('展开 ' + active + ' 的任务', nav).click();
    const leader = button(/^Smoke Leader，/, tasks);
    await leader.click();
    await expect(leader).toHaveAttribute('aria-current', 'page', { timeout });
    await visible(main.getByRole('heading', exact('Smoke Leader')));
    await visible(button(active, main));
    await visible(reply('Smoke seed Leader'));
    return 'The nested Leader row opened its conversation and project breadcrumb';
  });
  await step('03-worker', async () => {
    const disclosure = button(/（1 个 Worker）$/, main);
    await expect(disclosure).toHaveAttribute('aria-expanded', 'false', { timeout });
    await disclosure.click();
    await button(/^Worker Smoke Worker，/, main).click();
    const split = main.getByRole('region', exact('Worker Smoke Worker，只读'));
    await visible(reply('Smoke seed Worker', split));
    await expect(split.locator('textarea')).toHaveCount(0);
    await shot('03-worker-split');
    await button('关掉 Worker Smoke Worker', split).click();
    // The header's project breadcrumb is the way back to the Keeper (no separate 回 Keeper button).
    await button(active, main).click();
    await visible(reply(smithMessage));
    return 'Worker opened in a read-only split; the project breadcrumb returned to the Keeper transcript';
  });

  await step('04-ended-smith', async () => {
    await fireKeeper();
    await endSmith();
    await selectProject(active);
    await visible(reply(smithMessage));
    await visible(button('恢复会话', main));
    return 'The project row reopened the ended Keeper with its previous conversation and resume action';
  });
  await step('04-resume-smith', async () => {
    await button('恢复会话', main).click();
    await visible(composer);
    const originalRunning = (fleet) => fleet.sessions.find((session) =>
      session.ref.sessionId === smithId && session.hostStatus !== ended);
    let resumed;
    try {
      resumed = await rig.waitFleet(originalRunning, 'the original Keeper session to resume');
    } catch (error) {
      const matches = (await rig.owner.fleet()).sessions.filter((session) => session.cwd === rig.smith.cwd);
      const statuses = matches.map(({ ref, role, hostStatus }) => ({ original: ref.sessionId === smithId, role, hostStatus }));
      throw new Error(error.message + ' | Project session statuses: ' + JSON.stringify(statuses));
    }
    assert.equal(resumed.role, role.smith);
    await visible(reply(smithMessage));
    const prompt = 'Smoke resumed Keeper';
    await typeLine(composer, prompt);
    await rig.waitFleet((fleet) => originalRunning(fleet)?.lastText.includes(prompt), 'a reply from the original Keeper');
    await visible(reply(prompt));
    return 'The original Keeper ID resumed, retained its transcript and received a new reply';
  });
  await step('04-start-replacement', async () => {
    await endSmith();
    await visible(button('恢复会话', main));
    const replacement = await dispatchSmith(active, 'Smoke replacement Keeper', '04-start-replacement');
    assert.notEqual(replacement.ref.sessionId, smithId);
    return 'The ended Keeper composer started a different Keeper session and delivered its prompt';
  });

  await step('05-sidebar-session', async () => {
    await selectProject(active);
    await button('新建会话', nav).click();
    const start = main.locator('[data-start-page="desktop"]');
    await visible(start.getByRole('heading', exact(`在 ${active} 里做什么？`)));
    await start.getByRole('tab', exact('会话')).click();
    const prompt = 'Smoke sidebar session';
    await start.getByRole('textbox', exact('输入首条消息')).fill(prompt);
    await shot('05-sidebar-start');
    await button('启动会话', start).click();
    const session = await rig.waitFleet((fleet) => fleet.sessions.find((session) =>
      session.role === role.solo && session.cwd === rig.dirs[active] && session.lastText.includes(prompt)), 'new project session in fleet');
    await expect(start).toBeHidden({ timeout });
    await expect(soloRow(session)).toHaveAttribute('aria-current', 'page', { timeout });
    await visible(reply(prompt));
    return 'The sidebar start page opened a project session and delivered its first message';
  });

  await step('05-local-solo', async () => {
    await button('本机').click();
    const form = dialog('新建会话');
    await button('新建会话', dialog('本机')).click();
    await visible(form.getByLabel('电脑', { exact: true }));
    await expect(form.getByLabel('启动配置')).toHaveText(launcher, { timeout });
    const dir = rig.dirs['local-solo'];
    await form.getByRole('textbox', exact('工作目录')).fill(dir);
    await shot('05-local-form');
    await button('开启会话', form).click();
    const session = await rig.waitFleet((fleet) => fleet.sessions.find((candidate) =>
      candidate.role === role.solo && !candidate.projectId && candidate.cwd.endsWith(path.basename(dir))), 'new solo in fleet');
    await expect(form).toBeHidden({ timeout });
    await expect(soloRow(session)).toHaveAttribute('aria-current', 'page', { timeout });
    const prompt = 'Smoke local solo';
    await typeLine(composer, prompt);
    await visible(reply(prompt));
    return 'Started a solo session, selected its sidebar row and verified the reply';
  });

  await step('06-reply-link', async () => {
    // Observe the system browser hand-off instead of opening one.
    await rig.app.evaluate(({ shell }) => {
      globalThis.smokeOpened = [];
      shell.openExternal = async (url) => { globalThis.smokeOpened.push(url); };
    });
    const before = page.url();
    const windows = rig.app.windows().length;
    await typeLine(composer, 'Smoke link [docs](https://example.com/smoke?a=1) [preview](http://127.0.0.1:8765/) end');
    await visible(main.getByText(/^Echo: Smoke link/));
    const echo = main.getByText(/^Echo: Smoke link/).last();
    await echo.getByRole('link', exact('docs')).click();
    await echo.getByRole('link', exact('preview')).click({ modifiers: ['Meta'] });
    await page.evaluate(() => { window.open('https://example.com/window-open'); window.open('file:///etc/hosts'); });
    const expected = ['https://example.com/smoke?a=1', 'http://127.0.0.1:8765/', 'https://example.com/window-open'];
    await expect.poll(() => rig.app.evaluate(() => globalThis.smokeOpened), { timeout }).toEqual(expected);
    assert.equal(page.url(), before, 'the app window must not navigate');
    assert.equal(rig.app.windows().length, windows, 'links must not open app windows');
    return 'Reply links and window.open went to the system browser hand-off; file: was refused; the window stayed put';
  });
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
  async function step(name, action) {
    const start = logs.length;
    let result;
    try {
      result = { status: 'works', detail: await action() };
    } catch (error) {
      const notices = await page.getByRole('alert').allTextContents().catch(() => []);
      result = { status: 'broken',
        detail: redact([error.message.replace(/\u001b\[[\d;]*m/g, '').split('Call log:')[0].trim(), ...notices.filter(Boolean)].join(' | ')) };
    }
    try { result.screenshot = await shot(name); } catch (error) {
      result = { status: 'broken', detail: result.detail + ' | Screenshot: ' + redact(error.message.split('\n\n')[0]) };
    }
    records.push({ width, step: name, required: true, ...result, diagnostics: logs.slice(start) });
    console.log(width, name, result.status, result.detail);
    if (result.status !== 'works') process.exitCode = 1;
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
    const beforePair = await login.evaluate(() => window.bonfireDesktop.bootstrap());
    assert.deepEqual(beforePair.spaces, [], 'expected an empty fixture profile before pairing');
    assert.equal(beforePair.current, null);
    assert.equal(beforePair.active, null);
    // Pair through the actual bridge; the sign-in UI has its own smoke.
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
    await visible(navigation(page));
    await visible(page.getByRole('button', exact('本机')));
    rig.app = instance;
    await exercise(page, rig, step, shot);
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
  const results = [await run(1440)];
  await writeFile(path.join(shots, 'results.json'), JSON.stringify(results, null, 2) + '\n');
}

main().catch((error) => { console.error(redact(error.message)); process.exitCode = 1; });
