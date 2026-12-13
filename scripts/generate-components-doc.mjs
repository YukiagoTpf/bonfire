import { join } from "node:path";
import { generate, loadRegistry, table } from "./parity/registry.mjs";

export function generateComponents(root, components, check) {
  const doc = [
    "<!-- generated, edit design/components.json -->",
    "# 多端 agent 组件",
    "",
    "修改[登记表](../design/components.json)后运行 `node scripts/generate-components-doc.mjs`。状态和例外见[多端准则](multiplatform.md)。",
    "React 路径相对 `apps/web/src/`，Swift 路径相对 `apps/apple/Bonfire/`，gallery 名接在 `/dev/gallery/` 后。破折号表示尚无对应项。",
    "待补项列出现有实现和可查看的相近状态。预览只登记实际的 SwiftUI 预览名。",
    "",
    table(["组件", "React", "Swift", "共用数据", "gallery", "iOS 预览", "状态", "说明", "ID"],
      components.map(row => [row.meaning, row.react.map(file => file.slice("apps/web/src/".length)),
        row.swift.map(file => file.slice("apps/apple/Bonfire/".length)), row.testdata, row.gallery, row.preview,
        row.status, row.notes, row.id])),
  ].join("\n");
  generate(root, "components", { "docs/components.md": doc }, check);
}

if (import.meta.main) {
  const root = join(import.meta.dirname, "..");
  generateComponents(root, loadRegistry(root, "components"), process.argv.includes("--check"));
}
