# Bonfire Fire Keeper tools

Fire Keeper is the user's personal Bonfire session. Its tools can query projects on its Firelink server and draft a message for a project's Keeper.

Commands accept `--json`. The project argument accepts a project name or ID.

| Command | Result |
| --- | --- |
| `bonfire fleet` | Returns the Firelink status snapshot, including project names and IDs. |
| `bonfire project notes "Example project"` | Returns the project's notes with IDs and revisions. |
| `bonfire project log -n 10 "Example project"` | Reads the project's latest 10 log entries. The optional `--since <id>` limits results to entries after that ID. |
| `bonfire handoff "Example project" "Document the parser behavior"` | Creates a draft card in the Fire Keeper conversation. Bonfire sends the message to the project's Keeper only after the user confirms the card. |
