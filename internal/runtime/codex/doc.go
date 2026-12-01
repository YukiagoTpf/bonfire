// Package codex is the Bonfire runtime adapter for the Codex app-server protocol.
//
// One holder process runs one thread (decisions R2, A-Cx-2). The process is
// started as `codex app-server --listen stdio://`. Threads are persistent:
// ephemeral threads cannot queue, do not appear in thread/list, and cannot be
// resumed from the terminal.
//
// Live and historical tool rows use the same labels and per-file patch diffs.
// App-server plan updates replace the current checklist. Proposed plans remain
// conversation messages, including in history.
// Unknown app-server notifications are retained as hidden diagnostic events.
package codex
