import type { AgentKind, ToolCall } from "@/model/types";

export type CallSample = Omit<ToolCall, "id" | "startedAt" | "endedAt"> & { id?: string };

interface TranscriptSample {
  title: string;
  project: string;
  thinking: string;
  finding: string;
  change: string;
  answer: string;
  error: string;
  explore: CallSample[];
  edits: CallSample[];
  verify: CallSample[];
  live: CallSample;
}

const read = (summary: string, output: string): CallSample => ({ kind: "read", summary, output });
const search = (summary: string, output: string): CallSample => ({ kind: "search", summary, output });
const run = (summary: string, output: string, failed = false): CallSample => ({ kind: "run", summary, output, ...(failed ? { failed } : {}) });
const edit = (summary: string, diff: string, id?: string): CallSample => {
  const lines = diff.split("\n");
  const added = lines.filter((line) => line.startsWith("+")).length;
  const removed = lines.filter((line) => line.startsWith("-")).length;
  return { kind: "edit", summary, diff, ...(id ? { id } : {}), ...(added ? { added } : {}), ...(removed ? { removed } : {}) };
};

export const TRANSCRIPTS: Record<AgentKind, TranscriptSample> = {
  claude: {
    title: "限制会话查询耗时",
    project: "acme-api",
    thinking: "先追踪请求的 context，再核对连接池出错时的状态码。测试需要区分查询超时和客户端取消。",
    finding: "会话查询一直沿用请求的 context，连接池等多久都可以。当前测试只覆盖了成功路径。",
    change: "回归用例复现了问题。我会把超时放在存储层，并在处理器里保留原来的错误映射。",
    answer: [
      "## 会话查询上限已加到存储层",
      "每次查询最多 2 秒。上游先取消时，查询也会提前结束。",
      "- 为查询创建带截止时间的 context。\n- 测试覆盖超时与客户端取消。",
      "| 检查 | 结果 |\n| --- | ---: |\n| 目标包 | 2 |\n| 失败用例 | 0 |",
      "```go\nctx, cancel := context.WithTimeout(ctx, 2*time.Second)\ndefer cancel()\n```",
    ].join("\n\n"),
    error: "模型请求失败：服务端过载，已达到重试上限。",
    explore: [
      read("/home/me/acme-api/internal/session/store.go", "42  func (s *Store) Find(ctx context.Context, id string) (*Session, error) {\n43      return s.query(ctx, id)\n44  }"),
      search("context.WithTimeout", "internal/cache/cache.go:81:ctx, cancel := context.WithTimeout(ctx, time.Second)"),
      read("/home/me/acme-api/internal/session/store_test.go", "func TestFind(t *testing.T) {\n    s := newTestStore(t)\n    requireSession(t, s, \"demo\")\n}"),
      search("DeadlineExceeded", "internal/http/errors.go:27:case errors.Is(err, context.DeadlineExceeded):"),
      { kind: "web", summary: "Go context WithTimeout cancellation", output: "context package docs: canceling a context releases resources associated with it." },
    ],
    edits: [
      edit("/home/me/acme-api/internal/session/store.go", " func (s *Store) Find(ctx context.Context, id string) (*Session, error) {\n+\tctx, cancel := context.WithTimeout(ctx, s.queryTimeout)\n+\tdefer cancel()\n \treturn s.query(ctx, id)\n }"),
      edit("/home/me/acme-api/internal/session/store_test.go", [
        " func TestFind(t *testing.T) {",
        " \ts := newTestStore(t)",
        " \trequireSession(t, s, \"demo\")",
        " }",
        "+",
        "+func TestFindTimeout(t *testing.T) {",
        "+\tt.Run(\"query deadline\", func(t *testing.T) {",
        "+\t\ts := newSlowTestStore(t)",
        "+\t\ts.queryTimeout = 20 * time.Millisecond",
        "+\t\tctx := context.Background()",
        "+\t\t_, err := s.Find(ctx, \"demo\")",
        "+\t\tif !errors.Is(err, context.DeadlineExceeded) {",
        "+\t\t\tt.Fatalf(\"expected query timeout, got %v\", err)",
        "+\t\t}",
        "+\t\tif err := ctx.Err(); err != nil {",
        "+\t\t\tt.Fatalf(\"parent context was canceled: %v\", err)",
        "+\t\t}",
        "+\t})",
        "+",
        "+\tt.Run(\"parent canceled\", func(t *testing.T) {",
        "+\t\ts := newSlowTestStore(t)",
        "+\t\tctx, cancel := context.WithCancel(context.Background())",
        "+\t\tcancel()",
        "+\t\t_, err := s.Find(ctx, \"demo\")",
        "+\t\tif !errors.Is(err, context.Canceled) {",
        "+\t\t\tt.Fatalf(\"expected parent cancellation, got %v\", err)",
        "+\t\t}",
        "+\t})",
        "+}",
      ].join("\n")),
      edit("/home/me/acme-api/internal/http/errors.go", " case errors.Is(err, context.DeadlineExceeded):\n-\treturn http.StatusInternalServerError\n+\treturn http.StatusGatewayTimeout"),
      edit("/home/me/acme-api/config/default.yaml", " session:\n+  query_timeout: 2s\n   max_idle: 8"),
    ],
    verify: [
      run("go test ./internal/session -run TestFindTimeout -count=1", "--- FAIL: TestFindTimeout (0.21s)\n    store_test.go:48: expected query timeout, got <nil>\nFAIL", true),
      run("go test ./internal/session -run TestFindTimeout -count=1", "ok  acme-api/internal/session  0.083s"),
      run("go test ./internal/http -run TestErrorStatus -count=1", "ok  acme-api/internal/http  0.024s"),
    ],
    live: run("go test -race ./internal/session ./internal/http -v", "=== RUN   TestFindTimeout\n--- PASS: TestFindTimeout (0.08s)\n=== RUN   TestFindWithSlowConnection"),
  },
  codex: {
    title: "保留筛选条件切换页码",
    project: "web-shop",
    thinking: "Summary: Pagination rebuilds URL search params. Preserve the current filters and cover the back-button case.",
    finding: "页码按钮每次都会重建查询参数，把筛选条件丢掉。",
    change: "失败用例复现了问题。我会复制现有的 `URLSearchParams`，只改 `page`。",
    answer: [
      "## 页码切换会保留筛选",
      "分页链接从当前地址复制查询参数。点击下一页后，分类与排序保持原值。",
      "1. 复制当前参数。\n2. 只更新 `page`。",
      "| 地址参数 | 切页前 | 切页后 |\n| --- | --- | --- |\n| `page` | 1 | 2 |\n| `category` | books | books |",
      "```ts\nconst params = new URLSearchParams(current);\nparams.set('page', String(page));\n```",
    ].join("\n\n"),
    error: "模型请求失败：连接在返回内容前断开。",
    explore: [
      read("sed -n '1,100p' src/catalog/pagination.ts", "export function pageParams(page: number) {\n  return new URLSearchParams({ page: String(page) });\n}"),
      search("rg -n 'pageParams' src", "src/catalog/Catalog.tsx:64:  const href = pageParams(page + 1);"),
      read("sed -n '40,90p' src/catalog/Catalog.tsx", "const href = pageParams(page + 1);\nreturn <Link to={'?' + href}>下一页</Link>;"),
      search("rg -n 'category|sort' tests/catalog", "tests/catalog/catalog.spec.ts:55:  await page.goto('/catalog?category=books');"),
    ],
    edits: [
      edit("src/catalog/Catalog.tsx", "@@ -61,2 +61,2 @@ function Catalog() {\n-  const href = pageParams(page + 1);\n+  const href = pageParams(params, page + 1);\n   return <Link to={'?' + href}>下一页</Link>;", "patch-catalog"),
      edit("src/catalog/pagination.ts", "@@ -1,3 +1,5 @@\n-export function pageParams(page: number) {\n-  return new URLSearchParams({ page: String(page) });\n+export function pageParams(current: URLSearchParams, page: number) {\n+  const params = new URLSearchParams(current);\n+  params.set('page', String(page));\n+  return params;\n }", "patch-catalog#1"),
      edit("tests/catalog/catalog.spec.ts", "@@ -54,3 +54,4 @@\n   await page.goto('/catalog?category=books');\n   await page.getByRole('link', { name: '下一页' }).click();\n+  await expect(page).toHaveURL(/category=books.*page=2/);\n });", "patch-catalog#2"),
    ],
    verify: [
      run("npm test -- catalog", "FAIL tests/catalog/catalog.spec.ts\nExpected URL: /category=books.*page=2/\nReceived URL: /catalog?page=2", true),
      run("npm test -- catalog", "PASS tests/catalog/catalog.spec.ts (3 tests)"),
      run("npm run typecheck", "> tsc --noEmit"),
    ],
    live: { kind: "run", summary: "npm test -- catalog --reporter=verbose" },
  },
  pi: {
    title: "CSV 导入跳过空白记录",
    project: "notes",
    thinking: "先弄清楚 csv.DictReader 对带逗号空行的行为。空行可以跳过，但要保留有标题、正文为空的记录。",
    finding: "只有分隔符的 CSV 行会变成两个空字段，导入器仍将它记成一篇笔记。",
    change: "复现后，我会在导入器入口过滤空行，并用只有标题的记录验证过滤条件。",
    answer: [
      "## 空白 CSV 行已过滤",
      "标题或正文有内容的记录照常导入。只含空白、逗号或引号的行会跳过。",
      "- 清理字段两端的空格。\n- 保留仅有标题的记录。",
      "| 原始记录 | 导入数 |\n| --- | ---: |\n| 标题与正文 | 1 |\n| 只有空白 | 0 |",
      "```python\nif not any((value or '').strip() for value in row.values()):\n    continue\n```",
    ].join("\n\n"),
    error: "模型请求失败：上游响应超时。",
    explore: [
      read("/home/me/notes/notes/import_csv.py", "for row in csv.DictReader(source):\n    notes.append(Note(title=row['title'], body=row['body']))"),
      search("DictReader", "notes/import_csv.py:19:    for row in csv.DictReader(source):"),
      read("/home/me/notes/tests/test_import_csv.py", "def test_import_title_only():\n    assert import_csv(StringIO('title,body\\nTrip,\\n'))[0].title == 'Trip'"),
      search("test_import", "tests/test_import_csv.py:12:def test_import_title_only():"),
    ],
    edits: [
      edit("/home/me/notes/notes/import_csv.py", " for row in csv.DictReader(source):\n-    notes.append(Note(title=row['title'], body=row['body']))\n+    title = (row['title'] or '').strip()\n+    body = (row['body'] or '').strip()\n+    if title or body:\n+        notes.append(Note(title=title, body=body))"),
      edit("/home/me/notes/tests/test_import_csv.py", "+def test_import_skips_empty_fields():\n+    assert import_csv(StringIO('title,body\\n , \\n')) == []"),
    ],
    verify: [
      run("python -m pytest -q tests/test_import_csv.py -k empty", "E   AssertionError: assert [Note(title=' ', body=' ')] == []\n1 failed, 2 deselected", true),
      run("python -m pytest -q tests/test_import_csv.py", "... [100%]\n3 passed in 0.09s"),
      run("python -m ruff check notes/import_csv.py", "All checks passed!"),
    ],
    live: run("python -m pytest -v tests --durations=5", "tests/test_import_csv.py::test_import_skips_empty_fields PASSED\n"),
  },
  agy: {
    title: "保留响应中的请求 ID",
    project: "acme-api",
    thinking: "需要确认错误响应是否走过同一层中间件。若没有，先从错误写入前的位置加响应头。",
    finding: "错误分支会提前返回，请求 ID 没有写到响应头里。",
    change: "已有测试捕到了缺失的响应头。我会让错误回复使用同一个请求 ID，并记录到测试里。",
    answer: [
      "## 错误响应会返回请求 ID",
      "成功与失败都写入同一个响应头，可用它在日志中定位请求。",
      "- 把写响应头的动作移到错误检查之前。\n- 测试覆盖没有请求头时生成 ID 的情况。",
      "| 响应 | 状态 | 回传 ID |\n| --- | ---: | --- |\n| 成功 | 200 | 是 |\n| 无效输入 | 400 | 是 |",
      "```go\nw.Header().Set(\"X-Request-ID\", requestID)\n```",
    ].join("\n\n"),
    error: "模型请求失败：服务端暂时不可用。",
    explore: [
      read("/home/me/acme-api/internal/http/request_id.go", "func requestID(r *http.Request) string {\n    return r.Header.Get(\"X-Request-ID\")\n}"),
      search("grep_search", "internal/http/handler.go:53: id := requestID(r)\ninternal/http/request_id.go:11:func requestID(r *http.Request) string {"),
      read("/home/me/acme-api/internal/http/handler_test.go", "func TestBadRequest(t *testing.T) {\n    response := makeRequest(t, \"invalid\")\n    requireStatus(t, response, http.StatusBadRequest)\n}"),
      search("grep_search", "internal/http/handler.go:55: writeError(w, err)\ninternal/http/errors.go:18:func writeError(w http.ResponseWriter, err error) {"),
    ],
    edits: [
      { kind: "edit", summary: "/home/me/acme-api/internal/http/handler.go", output: "Successfully edited file. The response header is set before validation." },
      { kind: "edit", summary: "/home/me/acme-api/internal/http/handler_test.go", output: "Successfully edited file. Added an assertion for X-Request-ID on the 400 response." },
    ],
    verify: [
      run("go test ./internal/http -run TestBadRequest -count=1", "Command exited with code 1.\n--- FAIL: TestBadRequest\n    handler_test.go:32: X-Request-ID header is empty", true),
      run("go test ./internal/http -run TestBadRequest -count=1", "ok  acme-api/internal/http  0.017s"),
      run("go vet ./internal/http", "Command completed successfully."),
    ],
    live: { kind: "run", summary: "go test ./internal/http -count=10 -v" },
  },
  grok: {
    title: "压测报告标出跳过的样本",
    project: "acme-api",
    thinking: "先分开计数，再调整报告模板。跳过的样本不应该进入百分位计算。",
    finding: "报告把没有耗时的样本也算作执行过，执行总数与实际样本数对不上。",
    change: "单测已复现多算一条的情况。我会把跳过的样本单独计数，并更新报告模板。",
    answer: [
      "## 报告已拆分执行与跳过计数",
      "跳过的样本单独列出。百分位使用实际执行的样本。",
      "- JSON 导出增加 `skipped`。\n- 调整表格标题，注明样本数。",
      "| 分类 | 样本数 | p95 (ms) |\n| --- | ---: | ---: |\n| 执行 | 48 | 132 |\n| 跳过 | 2 | 0 |",
      "```ts\nconst measured = samples.filter((sample) => sample.durationMs !== null);\n```",
    ].join("\n\n"),
    error: "模型请求失败：流式连接在响应完成前关闭。",
    explore: [
      read("tools/bench/report.ts", "export function summarize(samples: Sample[]) {\n  return { total: samples.length, p95: percentile(samples, 0.95) };\n}"),
      search("rg -n 'durationMs|summarize' tools/bench", "tools/bench/report.ts:12:export function summarize(samples: Sample[]) {\ntools/bench/runner.ts:74:  return { durationMs: null };"),
      read("tools/bench/render.ts", "return `执行样本：${summary.total}`;"),
      search("rg -n 'skipped' tools/bench", "tools/bench/runner.ts:73:  if (sample.skipped) {"),
    ],
    edits: [
      edit("tools/bench/report.ts", "-  return { total: samples.length, p95: percentile(samples, 0.95) };\n+  const measured = samples.filter((sample) => sample.durationMs !== null);\n+  return { total: measured.length, skipped: samples.length - measured.length, p95: percentile(measured, 0.95) };"),
      edit("tools/bench/render.ts", "-  return `执行样本：${summary.total}`;\n+  return `执行样本：${summary.total}，跳过：${summary.skipped}`;"),
      edit("tools/bench/report.test.ts", "+it('counts skipped samples separately', () => {\n+  expect(summarize([{ durationMs: null }]).skipped).toBe(1);\n+});"),
    ],
    verify: [
      run("npx vitest run tools/bench/report.test.ts", "× counts skipped samples separately\nAssertionError: expected undefined to be 1", true),
      run("npx vitest run tools/bench/report.test.ts", "✓ tools/bench/report.test.ts (4 tests)\nTest Files  1 passed (1)"),
      run("npm run typecheck", "> tsc --noEmit"),
    ],
    live: run("npm run bench -- --samples 50 --format json", Array.from({ length: 27 }, (_, i) => "[bench] completed sample " + (i + 1) + "/50 in " + (93 + i % 11) + " ms").join("\n") + "\n[bench] running sample 28/50"),
  },
};
