# agy status-line fixtures

The table lists 24 sanitized visible screens from Antigravity CLI 1.5.26 (`herdr pane read --source visible --format ansi --raw`). The directory also includes `real-idle-branch-2row.ansi`, the original bug reproduction with a branch-first status line and `auto` mode.

The banner cwd is `/home/me/project`, `/home/me/project-wt`, or `/home/me/plain`. ANSI colour codes are unchanged. A shorter path may shift a column. Rule lines are the original bytes.

The profile used four status lines:

| Variant | What the status line is |
| --- | --- |
| custom | The colour-block script. Row 1 is a git branch, a linked worktree, or a folder, then the model, context, and a mode cell. Row 2 is quotas, and sometimes a plan tier and tok/s. |
| custom-plain | The same script with icons off. |
| one-line | One plain line, `status ok`. |
| stock | No `statusLine` setting. One row: a hint on the left, the model on the right. |

The screens in the table have no permission mode of `auto`, `plan`, or `accept-edits`. A busy custom row shows `working` or `tool_use` in the mode cell. `custom-repo-working` was saved while the body said `Generating...`. That frame's mode cell is empty.

`?` on an empty box opened the keyboard-shortcut overlay and covered the status line. `/` opened the command picker. `/model` opened the model overlay.

| File | Variant | First cell | Rows | State |
| --- | --- | --- | --- | --- |
| `custom-repo-idle.ansi` | custom | git branch `main ~1 ?1` | 2 | Idle after a one-word reply. Empty composer. |
| `custom-repo-draft.ansi` | custom | git branch `main ~1 ?1` | 2 | One-line draft `draft line`, not sent. |
| `custom-repo-draft-wrap.ansi` | custom | git branch `main ~1 ?1` | 2 | Draft wrapped to 3 composer rows. |
| `custom-repo-working.ansi` | custom | git branch `main ~1 ?1` | 2 | Working. `Generating...` above an empty composer. |
| `custom-repo-question.ansi` | custom | git branch `main ~1 ?1` | 2 | Question form, question 1/2, single choice, `Pick a color`. Mode cell `working`. |
| `custom-repo-permission.ansi` | custom | git branch `main ~1 ?1` | 2 | Run-command card for `printf hello`, cursor on Yes. Mode cell `tool_use`. |
| `custom-repo-slash.ansi` | custom | git branch `main ~1 ?1` | 2 | Command picker open on `/`. |
| `custom-repo-question-mark.ansi` | custom | not on screen | 0 | Keyboard-shortcut overlay. Status line covered. |
| `custom-repo-model.ansi` | custom | git branch `main ~1 ?1` | 2 | Switch Model overlay, with the effort slider. |
| `custom-plain-idle.ansi` | custom | folder `plain` | 2 | Idle, no conversation. Empty composer. |
| `custom-plain-question.ansi` | custom | folder `plain` | 2 | Question form, question 1/2, `Pick a color`. Mode cell `working`. |
| `custom-plain-permission.ansi` | custom | folder `plain` | 2 | Run-command card for `printf hello`. Mode cell `working`. |
| `custom-repo-wt-idle.ansi` | custom | worktree `feature` | 2 | Idle in a linked worktree. Empty composer. Row 2 is quotas only. |
| `custom-plain-repo-idle.ansi` | custom-plain | text `main ~1 ?1` | 2 | Idle, icons off. Empty composer. Row 2 is quotas only. |
| `custom-plain-repo-permission.ansi` | custom-plain | text `main ~1 ?1` | 2 | Run-command card for `printf hello`, icons off. Mode cell `tool_use`. |
| `one-line-repo-idle.ansi` | one-line | `status ok` | 1 | Idle, no conversation. Empty composer. |
| `one-line-repo-question.ansi` | one-line | `status ok` | 1 | Question form, question 1/2, `Pick a color`. |
| `one-line-repo-permission.ansi` | one-line | `status ok` | 1 | Run-command card for `printf hello`. |
| `stock-repo-idle.ansi` | stock | `? for shortcuts` | 1 | Idle after a one-word reply. Empty composer. |
| `stock-repo-draft.ansi` | stock | blank hint | 1 | One-line draft `draft line`. The hint is blank. |
| `stock-repo-working.ansi` | stock | `esc to cancel` | 1 | Working. `Generating...` above an empty composer. |
| `stock-repo-question.ansi` | stock | `esc to cancel` | 1 | Question form, question 1/2, `Pick a color`. |
| `stock-repo-permission.ansi` | stock | `esc to cancel` | 1 | Run-command card for `printf hello`. |
| `stock-repo-slash.ansi` | stock | `esc to cancel` | 1 | Command picker open on `/`. |

A tall pane still shows `sh-3.2$ agy` and the 1.5.26 banner above the TUI. Those lines are part of the visible screen.
