import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { afterAll, beforeAll, describe, expect, it } from "vitest";

// Reverse tests for the lint (docs/web-ui.md): each rule gets a sample
// that breaks it on purpose, and the real .oxlintrc.json must report it.
// One clean sample must pass, so a broken harness cannot look green.

const webRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");

interface Sample {
  /** The diagnostic code oxlint prints, e.g. "bonfire(no-static-style)". */
  code: string;
  /** Where the sample sits: rules differ by directory. */
  path: string;
  source: string;
}

const SAMPLES: Record<string, Sample> = {
  "no-native-title": {
    code: "bonfire(no-native-title)",
    path: "src/screens/NativeTitle.tsx",
    source: `export const X = () => <span className="truncate" title="the full name">name</span>;\n`,
  },
  "no-static-style": {
    code: "bonfire(no-static-style)",
    path: "src/screens/StaticStyle.tsx",
    source: `export const X = () => <div style={{ padding: 13, color: "#f00" }}>x</div>;\n`,
  },
  "no-emoji-icon": {
    code: "bonfire(no-emoji-icon)",
    path: "src/screens/EmojiIcon.tsx",
    source: `export const X = () => <span>✳</span>;\n`,
  },
  "no-decorative-animation (class)": {
    code: "bonfire(no-decorative-animation)",
    path: "src/screens/Bounce.tsx",
    source: `export const X = () => <div className="animate-bounce">x</div>;\n`,
  },
  "no-decorative-animation (style)": {
    code: "bonfire(no-decorative-animation)",
    path: "src/screens/Loop.tsx",
    source: `export const X = ({ name }: { name: string }) => <div style={{ animationName: name, animationIterationCount: "infinite" }}>x</div>;\n`,
  },
  "require-suppression-reason": {
    code: "bonfire(require-suppression-reason)",
    path: "src/model/Suppressed.ts",
    source: `// oxlint-disable-next-line no-debugger\ndebugger;\n`,
  },
  "no-legacy-shadow": {
    code: "bonfire(no-legacy-shadow)",
    path: "src/screens/LegacyShadow.tsx",
    source: `export const X = () => <div className="rounded-lg shadow-sm">x</div>;\n`,
  },
  "no-coarse-size": {
    code: "bonfire(no-coarse-size)",
    path: "src/screens/CoarseSize.tsx",
    source: `export const X = () => <button type="button" className="min-h-8 pointer-coarse:min-h-11">x</button>;\n`,
  },
  "spacing-scale (page)": {
    code: "bonfire(spacing-scale)",
    path: "src/screens/OffScale.tsx",
    source: `export const X = () => <div className="flex gap-5 pointer-coarse:px-2.5">x</div>;\n`,
  },
  "spacing-scale (primitive, brackets)": {
    code: "bonfire(spacing-scale)",
    path: "src/ui/OffScale.tsx",
    source: `export const pad = "px-[13px] py-10";\n`,
  },
  "type-scale (variant and arbitrary size)": {
    code: "bonfire(type-scale)",
    path: "src/ui/Tiny.tsx",
    source: `export const X = () => <span className="hover:text-[10px]">x</span>;\n`,
  },
  "type-scale (dynamic inline size)": {
    code: "bonfire(type-scale)",
    path: "src/ui/InlineSize.tsx",
    source: `export const X = ({ size }: { size: number }) => <span style={{ fontSize: size }}>x</span>;\n`,
  },
  "type-scale (out of range named size)": {
    code: "bonfire(type-scale)",
    path: "src/ui/Huge.tsx",
    source: `export const X = () => <span className="text-4xl">x</span>;\n`,
  },
  "type-scale (inline size in a local style object)": {
    code: "bonfire(type-scale)",
    path: "src/ui/LocalSize.tsx",
    source: `const labelStyle = { fontSize: 10 };\nexport const X = () => <span style={labelStyle}>x</span>;\n`,
  },
  "font-weight (semibold outside allowlist)": {
    code: "bonfire(font-weight)",
    path: "src/ui/HeavyLabel.tsx",
    source: `export const X = () => <span className="font-semibold">x</span>;\n`,
  },
  "font-weight (bold)": {
    code: "bonfire(font-weight)",
    path: "src/ui/HeavyHeading.tsx",
    source: `export const X = () => <h2 className="text-lg font-bold">x</h2>;\n`,
  },
  "mono-numeral (same string)": {
    code: "bonfire(mono-numeral)",
    path: "src/ui/MonoText.tsx",
    source: `export const X = () => <span className="font-mono tabular-nums">1</span>;\n`,
  },
  "mono-numeral (joined on one element)": {
    code: "bonfire(mono-numeral)",
    path: "src/ui/JoinedNumbers.tsx",
    source: `import { cn } from "./cn";\nexport const X = () => <span className={cn("font-mono", "tabular-nums")}>1</span>;\n`,
  },
  "mono-numeral (interpolated const)": {
    code: "bonfire(mono-numeral)",
    path: "src/ui/NumberTemplate.tsx",
    source: 'const digits = "tabular-nums";\nexport const style = `font-mono ${digits}`;\n',
  },
  "no-opacity-text (whole element)": {
    code: "bonfire(no-opacity-text)",
    path: "src/ui/FadedText.tsx",
    source: `export const X = () => <span className="hover:opacity-50">x</span>;\n`,
  },
  "no-opacity-text (colour alpha)": {
    code: "bonfire(no-opacity-text)",
    path: "src/ui/TextAlpha.tsx",
    source: `export const X = () => <span className="text-secondary/60">x</span>;\n`,
  },
  "shadcn no-raw-colors": {
    code: "shadcn(no-raw-colors)",
    path: "src/screens/RawColor.tsx",
    source: `export const X = () => <div className="bg-pink-500">x</div>;\n`,
  },
  "shadcn no-arbitrary-values": {
    code: "shadcn(no-arbitrary-values)",
    path: "src/screens/Arbitrary.tsx",
    source: `export const X = () => <div className="p-[13px]">x</div>;\n`,
  },
  "shadcn no-unknown-classes (removed weight)": {
    code: "shadcn(no-unknown-classes)",
    path: "src/screens/Bold.tsx",
    source: `export const X = () => <div className="font-bold">x</div>;\n`,
  },
  "shadcn no-restyle": {
    code: "shadcn(no-restyle)",
    path: "src/screens/Restyle.tsx",
    source: `import { Button } from "@/ui/Button";\nexport const X = () => <Button className="rounded-none p-6">x</Button>;\n`,
  },
  "jsx-a11y alt-text": {
    code: "jsx-a11y(alt-text)",
    path: "src/screens/NoAlt.tsx",
    source: `export const X = () => <img src="/a.png" />;\n`,
  },
  "jsx-a11y click on a div": {
    code: "jsx-a11y(no-static-element-interactions)",
    path: "src/screens/ClickDiv.tsx",
    source: `export const X = ({ go }: { go: () => void }) => <div onClick={go} onKeyDown={go}>x</div>;\n`,
  },
  "pages use primitives, not Base UI": {
    code: "eslint(no-restricted-imports)",
    path: "src/screens/BaseUi.tsx",
    source: `import { Menu } from "@base-ui/react/menu";\nexport const X = Menu.Root;\n`,
  },
  "the app does not import fixtures": {
    code: "eslint(no-restricted-imports)",
    path: "src/screens/Fixtures.tsx",
    source: `import { SCENARIOS } from "@/dev/fixtures/scenarios";\nexport const X = SCENARIOS;\n`,
  },
};

const CLEAN_PAGE: Sample = {
  code: "",
  path: "src/screens/Clean.tsx",
  source: `import { Button } from "@/ui/Button";\nexport const where = "my-mac";\nexport const X = ({ go }: { go: () => void }) => (\n  <div className="-mx-2 mt-0.5 flex gap-2 bg-surface p-4 text-secondary pointer-coarse:px-3">\n    <Button variant="primary" onClick={go}>发送消息</Button>\n  </div>\n);\n`,
};

const CLEAN: Record<string, Sample> = {
  "a clean page": CLEAN_PAGE,
  "type-scale keeps the ladder, line height, and colour": {
    code: "",
    path: "src/ui/TypeLadder.tsx",
    source: `export const X = () => <span className="text-2xs sm:text-md/6 text-secondary">1</span>;\n`,
  },
  "font-weight keeps normal and medium": {
    code: "",
    path: "src/ui/TwoWeights.tsx",
    source: `export const X = () => <div className="font-normal"><span className="font-medium">x</span></div>;\n`,
  },
  "font-weight permits semibold markdown headings and table headers": {
    code: "",
    path: "src/ui/Markdown.tsx",
    source: `export const X = () => <><h3 className="text-md font-semibold">x</h3><table><tbody><tr><th className="text-sm font-semibold">x</th></tr></tbody></table></>;\n`,
  },
  "mono-numeral keeps mutually exclusive choices": {
    code: "",
    path: "src/ui/SeparateNumbers.tsx",
    source: `import { cn } from "./cn";\nexport const X = ({ code }: { code: boolean }) => <span className={cn("text-xs", code ? "font-mono" : "tabular-nums")}>1</span>;\n`,
  },
  "no-opacity-text keeps disabled and animation states": {
    code: "",
    path: "src/ui/StateOpacity.tsx",
    source: `export const X = () => <button type="button" className="text-secondary disabled:opacity-45 transition-opacity starting:opacity-0">x</button>;\n`,
  },
  "a documented S1 suppression passes": {
    code: "",
    path: "src/ui/LegacyGroup.tsx",
    source: `// lint-allow:no-opacity-text design-system slice S1\n// oxlint-disable-next-line bonfire/no-opacity-text\nexport const offline = "opacity-60";\n`,
  },
};

interface Diagnostic {
  code: string;
  filename: string;
}

let probe = "";
let diagnostics: Diagnostic[] = [];

beforeAll(() => {
  mkdirSync(join(webRoot, "lint"), { recursive: true });
  probe = mkdtempSync(join(webRoot, "lint", "probe-"));
  const config = JSON.parse(readFileSync(join(webRoot, ".oxlintrc.json"), "utf8")) as { jsPlugins: string[]; $schema?: string };
  config.jsPlugins = config.jsPlugins.map((p) => (p.startsWith("./") ? join(webRoot, p) : p));
  delete config.$schema;
  writeFileSync(join(probe, ".oxlintrc.json"), JSON.stringify(config));
  const files = [...Object.values(SAMPLES), ...Object.values(CLEAN)].map((sample) => {
    const file = join(probe, sample.path);
    mkdirSync(dirname(file), { recursive: true });
    writeFileSync(file, sample.source);
    return file;
  });
  let output = "";
  try {
    output = execFileSync(join(webRoot, "node_modules", ".bin", "oxlint"), ["-c", join(probe, ".oxlintrc.json"), "-f", "json", ...files], {
      cwd: webRoot,
      encoding: "utf8",
    });
  } catch (error) {
    // Exit code 1: there are errors, which is the point.
    output = String((error as { stdout?: string }).stdout ?? "");
  }
  diagnostics = (JSON.parse(output.slice(output.indexOf("{"))) as { diagnostics: Diagnostic[] }).diagnostics;
}, 60_000);

afterAll(() => {
  if (probe) rmSync(probe, { recursive: true, force: true });
});

const codesFor = (sample: Sample) =>
  diagnostics.filter((d) => resolve(webRoot, d.filename) === join(probe, sample.path) || d.filename.endsWith(sample.path)).map((d) => d.code);

describe("each lint rule reports its broken sample", () => {
  for (const [name, sample] of Object.entries(SAMPLES)) {
    it(name, () => {
      expect(codesFor(sample)).toContain(sample.code);
    });
  }
  for (const [name, sample] of Object.entries(CLEAN)) {
    it(name, () => {
      expect(codesFor(sample)).toEqual([]);
    });
  }
});
