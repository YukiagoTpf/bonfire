# agy question and permission fixtures

Sanitized visible screens from Antigravity CLI 1.5.26 (`herdr pane read --source visible --format ansi --raw`) and slices of `transcript_full.jsonl`. Home and scratch paths are `/home/me/project`. The workspace label on the footer is `project`. ANSI colour codes are unchanged. A shorter path may shift a column; rule lines are the original bytes.

The narrow captures come from a pane whose layout width was 79 columns (the drawn rule is 76).

## Screens from the wide probe

| File | State |
| --- | --- |
| `q1-single.ansi` | 3-question form, question 1/3, single choice, cursor on 1 |
| `q1-down.ansi` | Same form, cursor on 2 |
| `q2-multi.ansi` | Question 2/3, multi-select, nothing ticked |
| `q2-toggled.ansi` | Question 2/3, Apple and Cherry ticked, cursor on 3 |
| `q2-writein-cursor.ansi` | Question 2/3, cursor on Write-in (`enter Write-in`) |
| `q2-writein-enter.ansi` | Write-in open, `Your answer:` empty |
| `q2-writein-typed.ansi` | Write-in with text typed |
| `q3-after-writein.ansi` | Question 3/3 after question 2 was submitted |
| `q2-back.ansi` | Question 2 seen again with Left; ticked rows keep their marks |
| `q1-back.ansi` | Question 1 seen again with Left; the chosen row has a check mark |
| `q3-again.ansi` | Question 3/3, cursor on 1 |
| `q3-large.ansi` | Question 3/3, cursor on 2 |
| `after-submit.ansi` | Form gone, history is `?` / `>` pairs, editor working |
| `single-one.ansi` | One question only (1/1) |
| `single-writein-open.ansi` | Write-in open on that single question |
| `single-writein-typed.ansi` | Write-in text typed on that single question |
| `single-after.ansi` | After that single question was submitted |
| `skip-before.ansi` | Two-question form, question 1, before Esc |
| `skip-after-esc1.ansi` | Esc on question 1 moved to question 2 |
| `skip-after-esc2.ansi` | Esc on the last question submitted both as skipped |
| `perm-cmd.ansi` | Run-command prompt, cursor on Yes |
| `perm-cmd-amend.ansi` | Tab on Yes: amend row |
| `perm-cmd-no-amend.ansi` | Tab on No: amend row, empty |
| `perm-cmd-no-typed.ansi` | Deny reason typed into the amend row |
| `perm-edit.ansi` | Create-file prompt |
| `perm-edit-existing.ansi` | Edit-file prompt |

## Transcript slices

Step indexes are the original `step_index` values.

| File | Steps | What |
| --- | --- | --- |
| `transcript-waiting.jsonl` | 0–1 | User input and the `ask_question` call. No result yet |
| `transcript-answered.jsonl` | 0–3 | Same call plus `A1`/`A2`/`A3` and the reply |
| `transcript-writein.jsonl` | 4–7 | Single question answered with write-in text |
| `transcript-skipped.jsonl` | 8–11 | Both answers are `User Skipped` |
| `transcript-perm-denied.jsonl` | 12–15 | `run_command` denied (`GENERIC` status `ERROR`), then the reason as a new `USER_INPUT` |
| `transcript-comma.jsonl` | 4–7 | Multi-select whose labels contain `", "`. Result line is `A2: Green, Lime, Blue` |

## Four-question form

Mix of single choice and multi-select. Captured by moving with Right before answering.

| File | State |
| --- | --- |
| `four-q1.ansi` | Question 1/4, single. Footer: `→ Next · enter Select` |
| `four-q2.ansi` | Question 2/4, multi, nothing ticked. Footer adds `← Back`, `→ Next`, `space Toggle`, `enter Submit` |
| `four-q3.ansi` | Question 3/4, single. Footer: `← Back · → Next · enter Select` |
| `four-q4.ansi` | Question 4/4, single. Footer: `← Back · enter Submit All` |

## Narrow pane

Options are long sentences. A space after `(Recommended)` starts a new screen row; the rest of the sentence wraps again when it is wider than the pane. Every visual row of the cursor option uses the cursor colour. Continuation rows are not indented and do not repeat `>` or `[ ]`.

| File | State |
| --- | --- |
| `narrow-q1-cursor1.ansi` | Question 1/2. Option 1 is three rows, cursor on 1 |
| `narrow-q1-cursor2.ansi` | Same question, cursor on the short option 2 |
| `narrow-multi.ansi` | Question 2/2, multi-select. Option 1 is three rows, with `[ ]` only on the first row |
| `narrow-both-cursor1.ansi` | Question 1/1. Both options start with `(Recommended)` and wrap. Cursor on 1 (three rows) |
| `narrow-both-cursor2.ansi` | Same question, cursor on 2 (two rows, all in the cursor colour) |
| `perm-narrow-cmd.ansi` | Run-command prompt after the mode icon was cycled off. The command wraps onto three rows. Options 2 and 3 wrap, and both name only the first token |

## Comma labels

| File | State |
| --- | --- |
| `comma-q2.ansi` | Last question, multi-select, options `Green, Lime`, `Blue`, `Red, Rose`, nothing ticked |
| `comma-ticked.ansi` | `Green, Lime` and `Blue` ticked, cursor on Blue |
