const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const { once } = require('node:events');
const { mkdir, readFile, realpath, stat, writeFile } = require('node:fs/promises');
const { homedir, hostname } = require('node:os');
const path = require('node:path');
const { setTimeout: pause } = require('node:timers/promises');
const { _electron } = require('../../web/node_modules/playwright');
const { expect } = require('../../web/node_modules/@playwright/test');
const { createRig, ended, role } = require('./open-session-rig.cjs');

const desktop = path.resolve(__dirname, '..');
const binary = path.resolve(process.argv[2] ?? path.join(desktop, 'release/mac-arm64/Bonfire.app/Contents/MacOS/Bonfire'));
const firelink = path.resolve(process.argv[3] ?? path.join(desktop, '.cache/test/firelink'));
const shots = path.resolve(process.argv[4] ?? path.join(desktop, '.cache/test/start-leader-shots'));
const timeout = 8_000;
const projectName = 'sample-worktree';
const englishPrompt = 'Smoke build sample report';
const chinesePrompt = '整理示例页面';
const keepPrompt = 'Smoke keep sample notes';
const state = { active: 1, ask: 2, kept: 3, removed: 4 }; // WorktreeState
const exact = (name) => ({ name, exact: true });
const visible = (locator) => expect(locator).toBeVisible({ timeout });
const keyOf = ({ machineId, envId, sessionId }) => `${machineId}/${envId}/${sessionId}`;
const privateValues = [homedir(), '/Users/' + path.basename(homedir()), hostname()].filter((value) => value.length > 3);
const redact = (value) => privateValues.reduce((text, secret) => text.replaceAll(secret, '[redacted]'), String(value))
  .replace(/(sha256:)[a-f0-9]{64}/gi, '$1[redacted]')
  .replace(/(bonfire kindle -pin \S+ https:\/\/127\.0\.0\.1:\d+ )\S+/g, '$1[redacted]');

async function addProject(rig) {
  const repo = path.join(path.dirname(rig.profile), projectName);
  const git = (...args) => execFileSync('/usr/bin/git', ['-C', repo, ...args], {
    env: rig.env, encoding: 'utf8', timeout: 5_000,
  }).trim();
  await mkdir(path.join(repo, 'src'), { recursive: true });
  await writeFile(path.join(repo, 'src', 'example.txt'), 'Sample source\n');
  git('init', '-q', '-b', 'main');
  git('add', 'src/example.txt');
  git('-c', 'user.name=Smoke Fixture', '-c', 'user.email=fixture@example.com', 'commit', '-qm', 'Seed sample project');
  const project = await rig.owner.call('addProject', { machineId: rig.machineId, envId: 'runtime', dir: repo });
  assert.equal(project.name, projectName);
  assert.ok(project.locations.some((location) => location.machineId === rig.machineId && location.dir === repo));
  return { project, repo, git };
}

async function checkOnDisk(repo, git, worktree, exists) {
  const { dir, branch } = worktree;
  const paths = git('worktree', 'list', '--porcelain').split('\n');
  assert.equal(paths.includes('worktree ' + dir), exists, 'worktree registration');
  assert.equal(paths.includes('branch refs/heads/' + branch), exists, 'worktree branch registration');
  assert.equal(git('branch', '--list', '--format=%(refname:short)', branch), exists ? branch : '', 'Git branch');
  if (exists) {
    assert.ok((await stat(dir)).isDirectory());
    assert.equal(await readFile(path.join(dir, 'src', 'example.txt'), 'utf8'), 'Sample source\n');
  } else {
    await assert.rejects(stat(dir), { code: 'ENOENT' });
  }
  const exclude = await readFile(path.join(repo, '.git', 'info', 'exclude'), 'utf8');
  assert.equal(exclude.split(/\r?\n/u).filter((line) => line === '/.bonfire/worktrees/').length, 1);
  assert.equal(git('branch', '--show-current'), 'main');
  assert.equal(git('status', '--porcelain', '--untracked-files=all'), '', 'main checkout must stay clean');
}

async function exercise(page, rig, { project, repo, git }, shot) {
  const nav = page.getByRole('navigation', exact('Fire Keeper、项目和设置'));
  const main = page.getByRole('main');
  const start = main.locator('[data-start-page="desktop"]');
  const pill = start.locator('[data-start-worktree-pill]');
  const projectRow = nav.locator(`[data-repo="${project.id}"]`);
  const context = main.locator('[data-worktree-context]');
  const starting = main.getByText('启动中', { exact: true });
  const button = (scope, name) => scope.getByRole('button', exact(name));
  const seen = new Set();

  async function startLeader(prompt, branchPattern, label) {
    await projectRow.click();
    await expect(projectRow).toHaveAttribute('aria-current', 'page', { timeout });
    await page.keyboard.press('Meta+n');
    await visible(start.getByRole('heading', exact(`在 ${projectName} 里做什么？`)));
    await expect(start.getByRole('tab', exact('Leader'))).toHaveAttribute('aria-selected', 'true', { timeout });
    await expect(pill).toBeEnabled({ timeout });
    await expect(pill).toHaveAttribute('aria-pressed', 'true', { timeout });
    const composer = start.getByRole('textbox', exact('说说要做的事，第一句会当成任务标题'));
    await composer.fill(prompt);
    const slugText = pill.locator('span.font-mono');
    await expect(slugText).toHaveText(branchPattern, { timeout });
    const slug = await slugText.innerText();
    await shot(label + '-draft');
    if (prompt === chinesePrompt) git('branch', slug, 'main');
    const branch = prompt === chinesePrompt ? slug + '-2' : slug;
    await button(start, '启动 Leader').click();
    if (prompt === englishPrompt) {
      await visible(starting);
      await expect(context).toContainText(`新分支 ${branch}`, { timeout });
      await shot(label + '-starting');
      await rig.releaseReply();
    }

    const { session, task } = await rig.waitFleet((fleet) => {
      const session = fleet.sessions.find((item) => item.projectId === project.id && !seen.has(keyOf(item.ref)));
      const task = session && fleet.tasks.find((item) => item.leaderSessionId === keyOf(session.ref));
      return session?.lastTurnEndedAtMs > 0n && task && { session, task };
    }, `new ${label} Leader and ledger task`);
    const key = keyOf(session.ref);
    seen.add(key);
    assert.equal(session.role, role.leader);
    assert.equal(session.userDriven, true);
    assert.notEqual(session.hostStatus, ended);
    assert.equal(session.workspaceName, projectName);
    const dir = path.join(repo, '.bonfire', 'worktrees', branch);
    const worktree = { dir, branch, base: 'main', repoRoot: repo, state: state.active };
    assert.deepEqual(session.worktree, { $typeName: 'bonfire.v1.SessionWorktree', ...worktree });
    assert.equal(session.cwd, dir);
    assert.equal(task.projectId, project.id);
    assert.equal(task.dir, dir);
    assert.equal(task.branch, branch);
    assert.equal(task.goal, prompt);
    await checkOnDisk(repo, git, worktree, true);
    await expect(start).toBeHidden({ timeout });
    await expect(starting).toBeHidden({ timeout });
    for (const text of [`新分支 ${branch}`, '从 main', `.bonfire/worktrees/${branch}`]) {
      await visible(context.getByText(text, { exact: true }));
    }
    await visible(main.getByRole('article').getByText(prompt, { exact: true }));
    await visible(main.getByText(prompt === chinesePrompt ? 'Echo: fixture prompt' : 'Echo: ' + prompt, { exact: true }));
    const rows = nav.getByRole('list', exact(projectName + ' 的任务'));
    await expect(rows.locator(`[data-tree-session="${key}"]`)).toHaveAttribute('aria-current', 'page', { timeout });
    await shot(label + '-active');
    console.log(`[pass] ${label}: ${slug} -> ${branch}; user-driven Leader, ledger task, sidebar, active worktree and clean main`);
    return { session, worktree, key, slug };
  }

  const cardFor = ({ key }) => main.locator(`[data-worktree-ask="${key}"]`);
  const needsYou = ({ key }) => nav.getByRole('region', exact('需要你')).locator(`[data-need-you="${key}"]`);
  const waitState = ({ key }, next) => rig.waitFleet((fleet) => fleet.sessions.some((session) =>
    keyOf(session.ref) === key && session.hostStatus === ended && session.worktree?.state === next),
  `ended worktree state ${next}`);

  async function endLeader(leader, label) {
    await rig.owner.call('endSession', { session: leader.session.ref, closePane: true });
    await waitState(leader, state.ask);
    await expect(needsYou(leader)).toContainText('worktree 留着还是删？', { timeout });
    await needsYou(leader).click();
    const card = cardFor(leader);
    await visible(card.getByText('worktree 留着还是删掉？', { exact: true }));
    await visible(card.getByText(leader.worktree.branch, { exact: true }));
    await shot(label + '-ask');
    return card;
  }

  async function checkRemoved(leader, label) {
    await waitState(leader, state.removed);
    await checkOnDisk(repo, git, leader.worktree, false);
    await expect(cardFor(leader)).toBeHidden({ timeout });
    await expect(needsYou(leader)).toBeHidden({ timeout });
    await expect(context).toBeHidden({ timeout });
    await shot(label + '-removed');
  }

  const first = await startLeader(englishPrompt, 'smoke-build-sample', '01-english');
  const today = new Date();
  const monthDay = [today.getMonth() + 1, today.getDate()].map((part) => String(part).padStart(2, '0')).join('');
  const second = await startLeader(chinesePrompt, new RegExp(`^leader-${monthDay}-[0-9a-f]{4}$`, 'u'), '02-chinese');

  const firstCard = await endLeader(first, '01-english');
  await button(firstCard, '删掉').click();
  await checkRemoved(first, '01-english');
  console.log('[pass] 01-english: startup shown; ASK shown in 需要你; clean delete removed worktree and branch');

  await nav.getByRole('list', exact(projectName + ' 的任务')).locator(`[data-tree-session="${second.key}"]`).click();
  const dirty = path.join(second.worktree.dir, 'uncommitted.txt');
  await writeFile(dirty, 'Sample unsaved change\n');
  const secondCard = await endLeader(second, '02-chinese');
  const confirm = page.getByRole('alertdialog', exact('仍然删掉这个 worktree？'));
  const requestDelete = async () => {
    await button(secondCard, '删掉').click();
    await visible(confirm.getByText('有 1 个文件没提交，删掉就没了', { exact: true }));
  };
  await requestDelete();
  await shot('02-chinese-confirm');
  await button(confirm, '取消').click();
  await expect(confirm).toBeHidden({ timeout });
  await visible(secondCard);
  await waitState(second, state.ask);
  await checkOnDisk(repo, git, second.worktree, true);
  assert.equal(await readFile(dirty, 'utf8'), 'Sample unsaved change\n');
  await shot('02-chinese-cancel');
  await requestDelete();
  await button(confirm, '仍然删掉').click();
  await expect(confirm).toBeHidden({ timeout });
  await checkRemoved(second, '02-chinese');
  assert.equal(git('branch', '--list', '--format=%(refname:short)', second.slug), second.slug, 'pre-existing branch');
  console.log('[pass] 02-chinese: one uncommitted file shown; cancel preserved it; forced delete removed only the new worktree and branch');

  const third = await startLeader(keepPrompt, 'smoke-keep-sample', '03-keep');
  const thirdCard = await endLeader(third, '03-keep');
  await button(thirdCard, '留着').click();
  await waitState(third, state.kept);
  await checkOnDisk(repo, git, third.worktree, true);
  await expect(thirdCard).toBeHidden({ timeout });
  await expect(needsYou(third)).toBeHidden({ timeout });
  await main.getByRole('button', { name: /的更多操作$/u }).click();
  await visible(page.getByRole('menuitem', exact('删掉 worktree')));
  await shot('03-keep-menu');
  console.log('[pass] 03-keep: KEPT preserved worktree and branch; session menu offers 删掉 worktree');
}

async function stopDesktop(app) {
  const child = app.process();
  if (child.exitCode !== null || child.signalCode !== null) return;
  const exited = once(child, 'exit');
  try {
    if (await Promise.race([app.close().then(() => true), pause(4_000, false, { ref: false })])) return;
  } finally {
    if (child.pid > 1 && child.exitCode === null && child.signalCode === null) child.kill('SIGKILL');
    await exited;
  }
}

async function main() {
  assert.equal(process.platform, 'darwin', 'run this smoke on macOS');
  await mkdir(shots, { recursive: true });
  const rig = await createRig({ binary, firelink, holdReplyFor: englishPrompt });
  let app, page;
  const shot = async (name) => {
    const mask = [page.getByRole('textbox', exact('工作目录')), page.getByRole('list', exact('项目位置'))];
    const shown = await page.locator('body').innerText();
    assert.equal(shown, redact(shown), 'Refusing to save a screenshot containing private data');
    await page.screenshot({ path: path.join(shots, `${name}.png`), animations: 'disabled', scale: 'css',
      mask, maskColor: '#888888', timeout });
  };
  try {
    const project = await addProject(rig);
    await mkdir(rig.profile, { mode: 0o700 });
    const macProfile = rig.profile.replace(/^\/private\/tmp\//u, '/tmp/');
    app = await _electron.launch({ executablePath: binary, env: rig.env,
      args: ['--user-data-dir=' + macProfile, '--use-mock-keychain', '--no-proxy-server',
        '--remote-debugging-address=127.0.0.1', '--enable-logging=stderr'], timeout: 20_000 });
    const login = await app.firstWindow({ timeout: 10_000 });
    assert.equal(await realpath(await app.evaluate(({ app }) => app.getPath('userData'))), rig.profile);
    const beforePair = await login.evaluate(() => window.bonfireDesktop.bootstrap());
    assert.deepEqual([beforePair.spaces, beforePair.current, beforePair.active], [[], null, null]);
    const space = app.waitForEvent('window', { timeout: 12_000 });
    await login.evaluate((invite) => window.bonfireDesktop.pair(invite), rig.desktopInvite);
    page = await space;
    page.setDefaultTimeout(timeout);
    await page.emulateMedia({ colorScheme: 'light' });
    const frame = await app.browserWindow(page);
    await frame.evaluate((win) => win.setSize(1440, 900));
    await page.waitForFunction(() => window.innerWidth === 1440, undefined, { timeout });
    await exercise(page, rig, project, shot);
  } catch (error) {
    const alerts = await page?.getByRole('alert').allTextContents().catch(() => []);
    for (const notice of alerts ?? []) console.error(redact(notice));
    throw error;
  } finally {
    try {
      if (app) await stopDesktop(app);
    } finally {
      await rig.dispose();
    }
  }
  console.log('[pass] packaged macOS Leader smoke; temporary app, Firelink, daemon, holders and agents stopped');
}

main().catch((error) => {
  console.error(redact(error.message));
  for (const { source, text } of error.rigLog ?? []) console.error(redact(`${source}: ${text}`));
  process.exitCode = 1;
});
