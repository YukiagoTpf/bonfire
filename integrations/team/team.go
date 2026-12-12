// Package team holds Bonfire's role guides (docs/architecture.md §5.8).
// The daemon appends the guide to the system prompt or prepends it to the
// first message, depending on the adapter's capabilities.
package team

import (
	_ "embed"
	"strings"
)

// Keeper is for a project's standing agent.
//
//go:embed keeper.md
var Keeper string

// Leader is for the agent running one piece of work.
//
//go:embed leader.md
var Leader string

// FireKeeper is for the user's personal agent.
//
//go:embed fire_keeper.md
var FireKeeper string

// Older transcripts can contain the previous guides as exact prefixes.

//go:embed legacy/before-tool-manuals/keeper.md
var previousKeeper string

//go:embed legacy/before-tool-manuals/leader.md
var previousLeader string

//go:embed legacy/before-tool-manuals/fire_keeper.md
var previousFireKeeper string

//
//go:embed legacy/keeper.md
var legacyKeeper string

//go:embed legacy/leader.md
var legacyLeader string

//go:embed legacy/before-user-leaders/keeper.md
var priorKeeper string

//go:embed legacy/before-user-leaders/leader.md
var priorLeader string

// StripGuide removes an entire leading guide followed by the prompt separator.
func StripGuide(text, separator string) string {
	for _, guide := range [...]string{
		Keeper, Leader, FireKeeper,
		previousKeeper, previousLeader, previousFireKeeper,
		priorKeeper, priorLeader, legacyKeeper, legacyLeader,
	} {
		if tail, ok := strings.CutPrefix(text, guide); ok {
			if prompt, ok := strings.CutPrefix(tail, separator); ok {
				return prompt
			}
		}
	}
	return text
}
