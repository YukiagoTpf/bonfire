import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { checkCopy } from "./check-copy.mjs";
import { extractJS, extractSwift, productionFile } from "./copy/strings.mjs";
import { checkText } from "./copy/rules.mjs";
import { loadGlossary, renderDoc, checkDoc } from "./generate-glossary-doc.mjs";

const root = join(import.meta.dirname, "..");
const glossary = loadGlossary(root);
const ids = (text, button = false) => checkText({ text, button }, glossary).map(hit => hit.rule);

for (const [rule, bad, good] of [
  ["leading-please", ["请重试", "  请登录"], ["请求超时", "操作失败，请重试"]],
  ["success", ["成功", "登录成功", "已成功复制"], ["已复制", "没成功", "没换成功", "未成功", "成功率"]],
  ["empty-filler", ["暂无记录", "还没有会话", "看板还没有列", "还没有时间记录"], ["添加电脑", "还没发出去", "还没有时用首字"]],
  ["quotes", ['打开"设置"', "打开“设置”"], ["打开「设置」", 'Use "Open"']],
  ["ellipsis", ["等待...", "Loading..."], ["等待…", "查看 https://example.org/a...b"]],
  ["punctuation", ["已完成,继续", "理由: 拒绝", "重试?", "打开 Firelink!", "第一步;第二步", "完成.", "任务(旧)",
    "打开 https://example.org/a,然后继续", "连接 Firelink: {}"],
    ["已完成，继续", "重试？", "时间 14:32", "{}:{} 后失效", "打不开 :{}", "图片-{}.png", "版本 1.0.2", "看 a.ts", "打开 https://example.org/a?b=c"]],
  ["spacing", ["等待5分钟", "打开Firelink", "Leader求助"], ["等待 5 分钟", "查看 {} 条", "Opus 5.5"]],
  ["bare-button", ["确定", "好的", "提交", "OK"], ["提交回答", "好", "取消"]],
  ["implementation-word", ["打开卡片", "弹窗", "关闭 chip", "Tooltip"], ["打开会话", "microchip", "tooltipsMenu"]],
  ["term.computer", ["添加机器"], ["添加电脑", "机器人", "机器学习"]],
  ["term.copy", ["拷贝命令"], ["复制命令"]],
  ["term.delete", ["删掉文件"], ["删除文件"]],
  ["term.new-session", ["开新会话", "新对话"], ["新建会话", "自己开一个会话", "打开新会话"]],
  ["term.new-task", ["派活", "关闭派活"], ["新建任务", "新建会话"]],
  ["term.needs-you", ["需要你", "{} 件等你"], ["待处理", "有 {} 项待处理"]],
  ["term.answer", ["要你回答", "有一个表单要你填写", "要你选择"], ["待回答", "有一个提问待回答"]],
  ["term.approve", ["要你批准", "要你允许", "等你批准"], ["有一个命令待批准"]],
  ["term.plan-approval", ["计划要你批", "计划等你批准"], ["计划待批"]],
  ["term.interrupted", ["工作中中断了 · 3 分钟前"], ["已中断 · 3 分钟前"]],
  ["term.working", ["在跑", "在跑的 Keeper", "{} 个 Worker 在跑"], ["工作中", "在跑的命令", "正在跑单测"]],
  ["term.solo", ["独行", "独行会话"], ["其他会话"]],
  ["term.keeper-started", ["Keeper 派的"], ["Keeper 开的"]],
  ["term.antigravity", ["Agy"], ["Antigravity", "运行 agy"]],
  ["term.firelink", ["连接 hub", "添加 Hub", "Firelink（Firelink）"], ["连接 Firelink", "GitHub", "查看 https://hub.example.org"]],
  ["term.project-keeper", ["{} 的 Keeper", "示例的 Keeper", "acme-api 的 Keeper"],
    ["{} Keeper", "3 个 Keeper", "工作中的 Keeper", "电脑上的 Keeper"]],
]) {
  test(rule, () => {
    for (const text of bad) {
      const hits = checkText({ text, button: true }, glossary);
      assert.ok(hits.some(hit => hit.rule === rule && /ui-guidelines 11\./.test(hit.message)), text);
    }
    for (const text of good) assert.deepEqual(ids(text, true), [], text);
  });
}

test("JSX, expression literals, props, templates and main process strings", () => {
  const rows = extractJS("view.tsx", [
    '// "请忽略"',
    'type Key = "机器"; const id = "hub"; console.log("请忽略");',
    '<Button aria-label="OK" className="chip"><span>提交</span></Button>;',
    '<Input title={"tooltip"} placeholder="请粘贴" />;',
    'const note = `还没有 ${n ? "机器" : name}，重试?`;',
    '<p>设置 &quot;名字&quot;</p>;',
  ].join("\n"));
  assert.deepEqual(rows.map(row => row.text), ["OK", "提交", "tooltip", "请粘贴", "还没有 {}，重试?", "机器", '设置 "名字"']);
  assert.ok(rows[0].button && rows[1].button);
  assert.equal(rows[4].line, 5);
  assert.deepEqual(ids("提交"), []);
  const desktop = extractJS("main.cjs", "const menu = { label: 'hub' }; throw new Error('请重试')");
  assert.deepEqual(desktop.map(row => row.text), ["hub", "请重试"]);
  assert.throws(() => extractJS("bad.tsx", "const a = <Button>"), /bad.tsx/);
});

test("Swift handles comments, escapes, interpolation, raw and multiline strings", () => {
  const source = String.raw`// "请忽略"
    /* outer /* "机器" */ "拷贝" */
    Button("确定") { save() }
    Text("打开 \"名字\"，\\路径")
    Text("还没有 \(count(format: "卡片")) 项")
    Text(#"请查看 \#(name) 的 Keeper"#)
    Text("""
      暂无记录
      先添加电脑
      """)
    LabeledContent("提交")
    Text("https://example.org") // "请忽略"
    Text("请再试")
  `;
  const rows = extractSwift(source);
  assert.deepEqual(rows.map(row => row.text), [
    "确定", '打开 "名字"，\\路径', "卡片", "还没有 {} 项", "请查看 {} 的 Keeper",
    "暂无记录 先添加电脑", "提交", "https://example.org", "请再试",
  ]);
  assert.equal(rows[0].button, true);
  assert.equal(rows[6].button, false);
  assert.equal(rows.at(-1).line, 13);
  const release = extractSwift('#if DEBUG\nText("请忽略")\n#else\nButton("OK")\n#endif');
  assert.deepEqual(release, [{ text: "OK", line: 4, button: true }]);
  assert.throws(() => extractSwift('Text("请重试)'), /unterminated/i);
});

test("only production source files", () => {
  for (const file of ["apps/web/src/dev/fixture.ts", "apps/web/src/Foo.test.tsx", "apps/web/src/__tests__/view.ts",
    "apps/web/src/fixtures/items.ts", "apps/web/src/protocol/types_pb.ts", "apps/web/src/X.demo.tsx",
    "apps/apple/Bonfire/App/DemoH+worktrees.swift", "apps/apple/Bonfire/Protocol/a.pb.swift",
    "apps/desktop/src/view.spec.cjs"]) assert.equal(productionFile(file), false, file);
  for (const file of ["apps/web/src/main.tsx", "apps/web/src/model/words.ts", "apps/apple/Bonfire/UI/Rows.swift",
    "apps/desktop/src/main.cjs"]) assert.equal(productionFile(file), true, file);
});

test("button labels, release branches and technical words in code", () => {
  const js = extractJS("view.tsx", [
    'if (BONFIRE_GALLERY) { show("请忽略"); } else { show("请登录"); }',
    '<button aria-label="提交" />;',
    '<div role="tooltip" data-name="chip">提示</div>;',
    '<Input placeholder="选择 &quot;文件&quot;" />;',
    '<span role="button">{busy ? "OK" : "提交回答"}</span>;',
  ].join("\n"));
  assert.deepEqual(js.flatMap(row => ids(row.text, row.button)), ["leading-please", "bare-button", "quotes", "bare-button"]);
  const swift = extractSwift('Button(action: save) { Text("OK") }\nButton {} label: { Label("好的", systemImage: "checkmark") }');
  assert.deepEqual(swift.flatMap(row => ids(row.text, row.button)), ["bare-button", "bare-button"]);
});

function fixture(t) {
  const dir = mkdtempSync(join(tmpdir(), "copy-check-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  for (const path of ["apps/web/src", "apps/desktop/src", "apps/apple/Bonfire", "copy", "docs"]) {
    mkdirSync(join(dir, path), { recursive: true });
  }
  const write = (path, content) => writeFileSync(join(dir, path), content);
  write("copy/glossary.json", JSON.stringify(glossary));
  write("docs/glossary.md", renderDoc(glossary));
  write("copy/baseline.json", "[]");
  return { dir, write };
}

test("agent name tables use display names and keep protocol IDs", t => {
  const { dir, write } = fixture(t);
  write("apps/web/src/words.ts", 'const names = { agy: "Agy" };');
  assert.throws(() => checkCopy(dir, []), /term.antigravity/);
  write("apps/apple/Bonfire/Words.swift", 'case "agy": "Agy"');
  assert.throws(() => checkCopy(dir, ["--ios"]), /term.antigravity/);
  write("apps/web/src/words.ts", 'const names = { agy: "Antigravity" };');
  write("apps/apple/Bonfire/Words.swift", 'case "agy": "Antigravity"');
  checkCopy(dir, []);
});

test("baseline counts duplicates, ignores line moves and never swaps or grows silently", t => {
  const { dir, write } = fixture(t);
  const run = (...args) => checkCopy(dir, args);
  const baseline = () => JSON.parse(readFileSync(join(dir, "copy/baseline.json")));
  const update = "--update-baseline";
  const file = "apps/web/src/view.tsx";
  const source = '<Button>请重试</Button>;';
  write(file, source);
  assert.throws(() => run(), /view.tsx:1.*leading-please/);
  assert.throws(() => run(update), /--allow-grow/);
  assert.deepEqual(baseline(), []);
  run(update, "--allow-grow");
  assert.deepEqual(baseline(), [{ file, rule: "leading-please", text: "请重试" }]);
  write(file, "\n\n<Button>  请重试  </Button>;");
  run();
  run("--ios");
  write(file, source + source);
  assert.throws(() => run(), /leading-please/);
  run(update, "--allow-grow");
  write(file, source);
  assert.throws(() => run(), /remove it from the baseline/);
  run(update);
  assert.equal(baseline().length, 1);
  write(file, '<Button>请登录</Button>;');
  assert.throws(() => run(update), /--allow-grow/);
  assert.equal(baseline()[0].text, "请重试");
  write(file, "");
  run(update);
  assert.deepEqual(baseline(), []);
  write("apps/apple/Bonfire/Screen.swift", 'Text("拷贝")');
  assert.throws(() => run("--ios"), /term.copy/);
  assert.throws(() => run("--ios", update, "--allow-grow"));
  assert.throws(() => run("--allow-grow"));
});

test("glossary changes drive the gate, invalid data and stale docs fail", t => {
  const { dir, write } = fixture(t);
  checkDoc(dir, glossary);
  const changed = structuredClone(glossary);
  changed.terms.find(term => term.id === "copy").forbidden.push({ text: "测试词", reason: "仅供测试" });
  write("copy/glossary.json", JSON.stringify(changed));
  assert.throws(() => checkDoc(dir, loadGlossary(dir)), /generate-glossary-doc/);
  assert.throws(() => checkCopy(dir, []), /generate-glossary-doc/);
  write("docs/glossary.md", renderDoc(changed).replaceAll("\n", "\r\n"));
  checkDoc(dir, changed);
  write("apps/desktop/src/main.cjs", "const title = '测试词'");
  assert.throws(() => checkCopy(dir, []), /term.copy/);
  for (const terms of [[], [glossary.terms[0], glossary.terms[0]], [{ ...glossary.terms[0], status: "unknown" }]]) {
    write("copy/glossary.json", JSON.stringify({ ...glossary, terms }));
    assert.throws(() => loadGlossary(dir));
  }
});
