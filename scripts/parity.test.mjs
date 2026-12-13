import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import test from "node:test";
import { checkParity } from "./check-parity.mjs";
import { generateComponents } from "./generate-components-doc.mjs";
import { generateIcons } from "./generate-icons-doc.mjs";
import { loadRegistry } from "./parity/registry.mjs";
import { swiftSource } from "./parity/source.mjs";

const barrel = "apps/web/src/ui/icons.tsx";
const react = "apps/web/src/ui/agent/Row.tsx";
const swift = "apps/apple/Bonfire/UI/Agent/Row.swift";
const baseline = "design/parity-baseline.json";
const exports = 'export { Hammer as WorkerIcon } from "lucide-react"; export type { LucideIcon as Icon } from "lucide-react";';

function fixture(t) {
  const root = mkdtempSync(join(tmpdir(), "check-parity-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const write = (path, data) => {
    mkdirSync(dirname(join(root, path)), { recursive: true });
    writeFileSync(join(root, path), typeof data === "string" ? data : JSON.stringify(data));
  };
  const icons = [{ id: "worker", meaning: "Worker", sf: "hammer", react: "WorkerIcon", lucide: "Hammer",
    status: "ok", basic: false, notes: "" }];
  const components = [{ id: "row", meaning: "Row", react: [react], swift: [swift], testdata: null,
    gallery: [], preview: [], status: "ok", notes: "" }];
  const warnings = [];
  const run = (...args) => checkParity(root, args, { allowPending: "", warn: message => warnings.push(message) });
  function save() {
    write("design/icons.json", { $schema: "./icons.schema.json", icons });
    write("design/components.json", { $schema: "./components.schema.json", components });
    generateIcons(root, icons, false);
    generateComponents(root, components, false);
  }
  mkdirSync(join(root, "docs"));
  write(react, 'import { WorkerIcon } from "../icons";');
  write(barrel, exports);
  write(swift, "Image(systemName: BonfireIcon.worker.systemName)");
  write(baseline, []);
  save();
  return { root, icons, components, save, run, warnings, write };
}

test("barrel matches by export and glyph, including aliases, local wrappers and types", t => {
  const { icons, save, run, write } = fixture(t);
  run();
  write(barrel, exports + 'export { Eye as MysteryIcon } from "lucide-react";');
  assert.throws(run, /Unregistered.*MysteryIcon/);
  write(barrel, "export const Mystery = 1;");
  assert.throws(run, /Missing export.*WorkerIcon[\s\S]*Unregistered.*Mystery/);
  write(barrel, exports.replace("Hammer", "Eye"));
  assert.throws(run, /WorkerIcon must use Hammer/);
  write(barrel, 'export * from "lucide-react";');
  assert.throws(run, /named icon exports/);
  icons[0].aliases = ["ToolIcon"];
  save();
  write(barrel, exports);
  assert.throws(run, /Missing export.*ToolIcon/);
  write(barrel, 'import { Hammer as H } from "lucide-react"; export const WorkerIcon = () => <H />; export { H as ToolIcon };');
  run();
});

test("direct lucide imports, re-exports, subpaths, dynamic imports and require fail outside icons.tsx", t => {
  const { run, write } = fixture(t);
  for (const source of [
    "import { Hammer } from 'lucide-react';", "export { Hammer } from 'lucide-react';",
    'import "lucide-react/dist/icons";', 'const lazy = import("lucide-react");',
    'const m = require("lucide-react");', 'import type { LucideProps } from "lucide-react";',
  ]) {
    write(react, "\n" + source);
    assert.throws(run, /Row.tsx:2.*lucide-react/);
  }
  write(react, '// import "lucide-react"\nconst text = "lucide-react";');
  run();
});

test("Swift checks real literal arguments and ternaries, not comments, dynamic values or subsequent labels", () => {
  const swift = [
    '/* outer /* Image(systemName: "fake") */ */ // systemName: "fake"',
    'Text(#"systemImage: "fake""#)',
    'Image(systemName: /* icon */ #"hammer"#)',
    'Label("Run", systemImage:\n "ter\\u{6d}inal")',
    'Image(systemName: test() ? "pin" : "pin.slash")',
    '  .accessibilityLabel(active ? "yes" : "no")',
    'Button("View", systemImage: flag ? dynamic() : "eye") {}',
    'Text("\\(Image(systemName: "in.text"))")',
    'Image(systemName: BonfireIcon.worker.systemName)',
    'Image(systemName: "square.\\(size)")',
    '#if DEBUG\nImage(systemName: "debug")\n#endif',
  ].join("\n");
  const { symbols } = swiftSource(swift);
  assert.deepEqual(symbols.map(hit => hit.sf), ["hammer", "terminal", "pin", "pin.slash", "eye", "in.text", "debug"]);
  assert.equal(symbols[1].line, 5);
});

test("baseline counts occurrences per file and only shrinks, even when updating", t => {
  const { root, run, write } = fixture(t);
  const entry = { file: swift, sf: "old" };
  const usage = 'Image(systemName: "old")\n';
  const read = () => JSON.parse(readFileSync(join(root, baseline)));
  write(swift, "\n" + usage);
  assert.throws(run, /Row.swift:2.*old/);
  write(baseline, [entry]);
  run();
  write(swift, usage.repeat(2));
  assert.throws(() => run("--update-baseline"), /Refusing/);
  assert.deepEqual(read(), [entry]);
  write(swift, usage.replace("old", "other"));
  assert.throws(() => run("--update-baseline"), /unregistered.*other/);
  write(swift, "");
  write("apps/apple/Widgets/View.swift", usage);
  assert.throws(run, /Widgets\/View.swift/);
  write("apps/apple/Widgets/View.swift", "");
  assert.throws(run, /Stale baseline/);
  run("--update-baseline");
  assert.deepEqual(read(), []);
  assert.throws(() => run("--allow-grow"), /Usage/);
  write(baseline, [{ file: swift }]);
  assert.throws(run, /Invalid entry/);
});

test("duplicate glyphs on either platform fail except basic shapes, duplicate exports always fail", t => {
  const { icons, save, run, write } = fixture(t);
  icons.push({ ...icons[0], id: "other", meaning: "Other", react: "OtherIcon" });
  write(barrel, exports + 'export { Hammer as OtherIcon } from "lucide-react";');
  save();
  assert.throws(run, /Duplicate sf glyph hammer[\s\S]*Duplicate lucide glyph Hammer/);
  for (const icon of icons) Object.assign(icon, { basic: true, sf: "chevron.left", lucide: "ChevronLeft" });
  write(barrel, 'export { ChevronLeft as WorkerIcon, ChevronLeft as OtherIcon } from "lucide-react";');
  save();
  run();
  icons[1].react = "WorkerIcon";
  save();
  assert.throws(run, /Duplicate React/);
});

test("explicit fills share a meaning and are generated, scanned and checked for collisions", t => {
  const { root, icons, run, save, write } = fixture(t);
  write(swift, 'Image(systemName: "hammer.fill")');
  assert.throws(run, /unregistered SF Symbol: hammer.fill/);
  icons[0].sfFilled = "hammer.fill";
  save();
  run();
  const source = readFileSync(join(root, "apps/apple/Bonfire/UI/BonfireIcon.swift"), "utf8");
  assert.match(source, /case \.workerFilled: "hammer\.fill"/);
  icons.push({ id: "other", meaning: "Other", sf: "hammer.fill", status: "pending", basic: false,
    react: null, lucide: null, notes: "No export" });
  save();
  assert.throws(run, /Duplicate sf glyph hammer.fill/);
  icons[1].id = "workerFilled";
  save();
  assert.throws(run, /Duplicate Swift case/);
});

test("registry validation rejects unknown fields, missing sides, invalid paths, duplicate IDs and missing reasons", t => {
  const { root, icons, components, write } = fixture(t);
  for (const icon of [{ sf: null }, { sfFilled: "other.fill" }, { lucide: null }, { basic: true }, { extra: 1 }, { status: "pending" },
    { status: "exception", notes: " " }, { id: "bad-name" }, { react: "Bad()" }, { status: "unknown" }]) {
    write("design/icons.json", { $schema: "./icons.schema.json", icons: [{ ...icons[0], ...icon }] });
    assert.throws(() => loadRegistry(root, "icons"), /Invalid/);
  }
  for (const rows of [[], [...components, ...components], ...[
    { swift: [] }, { react: [] }, { react: ["apps/web/src/../view.tsx"] }, { testdata: "../data.json" },
    { status: "pending" }, { gallery: "not-a-list" },
  ].map(values => [{ ...components[0], ...values }])]) {
    write("design/components.json", { $schema: "./components.schema.json", components: rows });
    assert.throws(() => loadRegistry(root, "components"), /Invalid/);
  }
});

test("both agent directories are recursive and every listed source file must exist", t => {
  const { components, run, write, save } = fixture(t);
  write("apps/web/src/ui/agent/index.ts", 'export * from "./Row";');
  write("apps/web/src/ui/agent/Row.test.tsx", "");
  run();
  write("apps/web/src/ui/agent/nested/Web.tsx", "");
  write("apps/apple/Bonfire/UI/Agent/nested/Apple.swift", "");
  assert.throws(run, /Unregistered.*Web.tsx[\s\S]*Unregistered.*Apple.swift/);
  components[0].react.push("apps/web/src/ui/agent/Missing.tsx");
  save();
  assert.throws(run, /missing file.*Missing.tsx/);
});

test("shared data needs a file and actual web and Swift test literals, including XcodeGen bundle paths", t => {
  const { components, run, write, save } = fixture(t);
  const path = "testdata/home-model/vectors.json";
  components[0].testdata = path;
  save();
  assert.throws(run, /missing file.*vectors.json/);
  write(path, []);
  write("apps/web/src/Row.test.tsx", '// "testdata/home-model/vectors.json"');
  write("apps/apple/BonfireTests/Row.swift", '// "testdata/home-model/vectors.json"');
  assert.throws(run, /no web test[\s\S]*no Swift test/);
  write("apps/web/src/Row.test.tsx", 'new URL("../../../testdata/home-model/vectors.json", import.meta.url);');
  write("apps/apple/BonfireTests/Row.swift", 'bundle.url(forResource: "vectors", withExtension: "json")');
  assert.throws(run, /no Swift test/);
  const project = "targets:\n  BonfireTests:\n    sources:\n      - path: ../../" + path + "\n        buildPhase: resources\n";
  write("apps/apple/project.yml", project.replace("home-model", "other"));
  assert.throws(run, /no Swift test/);
  write("apps/apple/project.yml", project);
  run();
  write("apps/apple/BonfireTests/Row.swift", 'load("testdata/home-model/vectors.json")');
  run();
});

test("generated docs and Swift code cannot drift", t => {
  const { run, write, save } = fixture(t);
  for (const path of ["docs/icons.md", "docs/components.md", "apps/apple/Bonfire/UI/BonfireIcon.swift"]) {
    write(path, "old");
    assert.throws(run, /Stale.*generate-/);
    save();
  }
  run();
});

test("pending rows warn with reasons and block dist unless explicitly overridden", t => {
  const { root, icons, components, run, warnings, save } = fixture(t);
  run("--dist");
  icons.push({ ...icons[0], id: "scan", meaning: "Scan", sf: "qrcode", lucide: null, react: null,
    status: "exception", notes: "Camera" });
  save();
  run("--dist");
  assert.deepEqual(warnings, []);
  Object.assign(icons[1], { status: "pending", notes: "Missing export" });
  Object.assign(components[0], { status: "pending", notes: "Missing state" });
  save();
  run();
  assert.match(warnings[0], /scan.*Missing export/);
  assert.match(warnings[1], /row.*Missing state/);
  assert.throws(() => run("--dist"), /Blocked dist: 2/);
  const warn = message => warnings.push(message);
  assert.throws(() => checkParity(root, ["--dist"], { allowPending: "true", warn }), /Blocked dist/);
  checkParity(root, ["--dist"], { allowPending: "1", warn });
  assert.equal(warnings.length, 8);
});
