// Package team holds the instructions Bonfire gives a keeper and a leader
// (docs/architecture.md §5.8). The daemon adds them to the agent's system
// prompt (Claude) or puts them before its first message (Codex, Pi).
package team

import _ "embed"

// Keeper is for a project's standing agent.
//
//go:embed keeper.md
var Keeper string

// Leader is for the agent running one piece of work.
//
//go:embed leader.md
var Leader string
