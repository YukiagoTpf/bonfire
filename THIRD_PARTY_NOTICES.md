# 第三方代码

仓库里直接包含的第三方文件。完整依赖见 `go.mod`、`apps/android/gradle/libs.versions.toml`、`apps/apple/project.yml`、`apps/web/package.json` 和 `apps/desktop/package.json`（npm 依赖都钉了确切版本）。

| 文件 | 来源 | 许可证 |
| --- | --- | --- |
| `scripts/check-copy.mjs`、`scripts/copy/rules.mjs`、`scripts/generate-glossary-doc.mjs` | 改写自 [Cindy](https://github.com/makecindy/cindy/tree/a8cceb06b1/scripts) 的 `check-i18n-glossary.mjs`、`shared/glossary-rules.mjs`、`generate-glossary-doc.mjs` 和 `shared/glossary-doc.mjs`（Copyright 2026 XD Inc.） | [Apache-2.0](LICENSES/Apache-2.0.txt) |
| `apps/android/gradlew`、`apps/android/gradlew.bat`、`apps/android/gradle/wrapper/gradle-wrapper.jar` | [Gradle](https://github.com/gradle/gradle) 9.8.2 生成的 wrapper | Apache-2.0 |
| `apps/web/lint/rules/no-native-title.ts`、`apps/web/lint/rules/require-suppression-reason.ts` | 改写自 [t3code](https://github.com/pingdotgg/t3code) 的 `oxlint-plugin-t3code`（`no-native-title-tooltip`、`require-suppression-reason`）（Copyright (c) 2026 T3 Tools Inc.） | MIT |
| `apps/web/src/ui/Overlay.tsx`、`apps/web/src/ui/Button.tsx`、`apps/web/src/ui/Card.tsx` | 改写自 [coss ui](https://github.com/cosscom/ui) 的 `packages/ui/src/components/{drawer,button,card}.tsx`（抽屉拖拽进度、按钮内高光与按下、托盘卡片高光）（Copyright (c) 2025 coss.com and Origin UI） | MIT |
| `apps/web/src/ui/agent/ToolTrail.tsx`、`apps/web/src/ui/agent/Changes.tsx`、`apps/web/src/ui/agent/TaskList.tsx`、`apps/web/src/ui/agent/ApprovalCard.tsx` | 改写自 [beautifului](https://github.com/TurboKach/ai-native-react-components) 的 `components/{tool-chips,diff-table,task-rows,approval-card}.tsx`（工具行悬停箭头切换、行内 diff 表、步骤编号环、提问分页）（Copyright (c) 2026 Turbo） | MIT |
| `apps/web/src/ui/agent/ToolTrail.tsx`、`apps/web/src/ui/agent/TaskList.tsx`、`apps/web/src/ui/agent/TeamTree.tsx`、`apps/web/src/ui/agent/ApprovalCard.tsx` | 改写自 [affectui](https://github.com/flohoeller/affectui) 的 `components/{tool-call-card-clean,progress-tracker-clean,tree-view-clean,decision-inbox-clean}.tsx`（出错自动展开与 220 px 渐隐、树引导线、审批 900 ms 确认停留）（Copyright (c) 2026 Florian Höller (adfects)） | MIT |
| `design/agent-logos/*.svg`（及生成的 `apps/web/src/ui/agentLogos.gen.ts`、`apps/apple/Bonfire/Assets.xcassets/AgentLogos/`） | 取自 [lobe-icons](https://github.com/lobehub/lobe-icons) 的 `claude-color`、`codex`、`pi`、`antigravity-color`、`grok`（Copyright (c) 2023 LobeHub）。logo 是各产品方的商标（Claude 属于 Anthropic，Codex 属于 OpenAI，Antigravity 属于 Google，Grok 属于 xAI，Pi 属于它的作者），这里只用来标明是哪个 agent，不表示和它们有关联或得到认可 | MIT |
| `internal/runtime/acp/agy_questions.go` | 改写自 [t3code](https://github.com/pingdotgg/t3code) 的 `AntigravityProtocol.ts` 和 `elicitationForm.ts`（Copyright (c) 2026 T3 Tools Inc.） | MIT |

通过包管理器引入、版本钉死、要单独说明的依赖：

| 依赖 | 用在 | 许可证 |
| --- | --- | --- |
| [AndroidX WebKit](https://developer.android.com/jetpack/androidx/releases/webkit) `androidx.webkit:webkit` 1.18.0 | Android 界面的本地资源加载和消息桥 | Apache-2.0 |
| [@shadcn/lint](https://github.com/shadcn-ui/lint) 0.2.5（连同它依赖的 `cn` 0.4.0） | Web 客户端的 lint（`apps/web/.oxlintrc.json`），只在开发时用 | MIT |
| [xterm.js](https://github.com/xtermjs/xterm.js)（`@xterm/xterm` 6.0.0、`@xterm/addon-fit` 0.11.0） | Web 的 herdr 终端与网格尺寸测量 | MIT |
| [Electron](https://github.com/electron/electron/blob/main/LICENSE) 45.5.0 | 桌面运行时。安装包随 Electron 带第三方许可证 | MIT |
| [electron-builder](https://github.com/electron-userland/electron-builder/blob/master/LICENSE) 26.18.1 | 桌面打包 | MIT |
| [ws](https://github.com/websockets/ws/blob/master/LICENSE) 8.23.1 | 桌面主进程的 WebSocket 客户端 | MIT |
| [jsQR](https://github.com/cozmo/jsQR/blob/master/LICENSE) 1.4.0 | 桌面读取本地配对二维码图片 | Apache-2.0 |
| [go-qrcode](https://github.com/skip2/go-qrcode) `da1b6568686e` | Firelink 邀请和桌面登录请求的二维码 | MIT |
