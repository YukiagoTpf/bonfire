# Bonfire Keeper tools

A Keeper is a project's standing Bonfire session. A Keeper can start Leader sessions with `bonfire team spawn --role leader <task>`. Leaders started by the user are labelled “driven by the user” in team status.

## Team commands

Team commands accept `--json` for the hub's reply. A session can be identified by its ID, ID prefix or title.

| Command | Result |
| --- | --- |
| `bonfire team spawn --role leader [--task <task-id>] [--title <name>] [--dir <dir>] [--agent <launcher>] [--machine <name>] [--model <model>] [--effort <effort>] [--mode <mode>] "<task>"` | Starts a Leader session and returns its ID. Use --task to join an open task in this project. |
| `bonfire team status [<session>…]` | Returns Leader states, briefs and open cards. |
| `bonfire team wait [<session>…] [--until done\|needs\|any] [--timeout <seconds>]` | Waits for a turn to finish or a card to open on a Leader started by the Keeper. Defaults to `any` and a 600-second timeout. |
| `bonfire team send <session> "<text>"` | Sends a message to a Leader. |
| `bonfire team answer <card> <answer>…` | Answers a pending Leader card by ID or ID prefix. |
| `bonfire team escalate --card <card> [--file <path>]…` or `bonfire team escalate [--file <path>]… "<question>"` | Puts a question or an existing card on the user's home page. |
| `bonfire team brief [--goal <goal>] [--now <status>] [--ask <question>] [--outcome <result>]` | Sets the session brief shown on the user's home page. |
| `bonfire team stop <session>` | Ends a Leader session and its running descendants. |

Question cards take one option label or text answer per question. Plan cards take `approve` or `reject <feedback>`. Permission cards take `allow`, `session`, `always` or `deny [reason]`, subject to the scopes the card offers.

`--card` forwards the card's attachments. The escalation also carries files shared with `bonfire share` in the current turn and files added with the repeatable `--file <path>` option.

## Project ledger

Project commands accept `--json`. Note kinds are `decision`, `convention`, `open` and `pitfall`.

| Command | Result |
| --- | --- |
| `bonfire project notes` | Reads project notes with their IDs and revisions. |
| `bonfire project log -n 10` | Reads the latest 10 log entries. The optional `--since <id>` limits results to entries after that ID. |
| `bonfire project note add decision "Parser input" "Empty input is valid"` | Creates a note pending user review. Arguments are kind, title and body. |
| `bonfire project note edit note-id 2 decision "Parser input" "Whitespace is valid"` | Updates a note by ID and current revision, with the given kind, title and body. |
| `bonfire project add "Parser changes passed review"` | Adds the given text to the project log. |
