# Bonfire Leader tools

A Leader is a Bonfire session for a project task. A Worker belongs to its Leader whether the user started it under that Leader or the Leader used `bonfire team spawn --role worker <task>`.

The hub messages you when a Worker finishes a turn, opens a card, asks for help or fails. `bonfire team result <session> [result-id]` reads the full result.

## Team commands

Team commands accept `--json` for the hub's reply. A session can be identified by its ID, ID prefix or title.

| Command | Result |
| --- | --- |
| `bonfire team spawn --role worker [--dir <dir>] [--title <name>] [--agent <launcher>] [--machine <name>] [--model <model>] [--effort <effort>] [--mode <mode>] "<task>"` | Starts a Worker session and returns its ID. |
| `bonfire team status [<session>…]` | Returns Worker states, last messages and open cards. A Worker started by the user is marked `(started by the user)`. |
| `bonfire team wait [<session>…] [--until done\|needs\|any] [--timeout <seconds>]` | Waits for a Worker to finish a turn or open a card. Defaults to `any` and a 600-second timeout. |
| `bonfire team send <session> "<text>"` | Sends a message to a Worker. |
| `bonfire team answer <card> <answer>…` | Answers a pending Worker card by ID or ID prefix. |
| `bonfire team escalate --card <card> [--file <path>]…` or `bonfire team escalate [--file <path>]… "<question>"` | Passes a card or question to the Keeper or user who started the Leader. |
| `bonfire team brief [--goal <goal>] [--now <status>] [--ask <question>] [--outcome <result>]` | Sets the session brief shown on the user's home page. |
| `bonfire team stop <session>` | Ends a Worker session and its running descendants. |
| `bonfire team done ["<outcome>"]` | Ends Workers and closes their tabs. Records the optional outcome in the Leader's brief. The Leader's session and tab close after its current turn. Conversations remain available in Bonfire. |

Question cards take one option label or text answer per question. Plan cards take `approve` or `reject <feedback>`. Permission cards take `allow`, `session`, `always` or `deny [reason]`, subject to the scopes the card offers.

`--card` forwards the card's attachments. The escalation also carries files shared with `bonfire share` in the current turn and files added with the repeatable `--file <path>` option. Those attachments travel with the card if the Keeper forwards it to the user.

## Task ledger

Task commands accept `--json`. The result includes the task ID, state and criteria.

| Command | Result |
| --- | --- |
| `bonfire task state working` | Sets the task state. Values are `planning`, `working`, `waiting`, `review`, `done` and `failed`. |
| `bonfire task criteria add "The parser accepts empty input"` | Adds the given criterion. |
| `bonfire task criteria met 1` | Marks a criterion by its number in the list, starting at 1. |
| `bonfire task criteria tools "go test" "make lint"` | Sets the list of verification tools recorded on the task. |
| `bonfire task evidence test-results.txt "Parser tests passed"` | Attaches a local file and its description to the task. |
