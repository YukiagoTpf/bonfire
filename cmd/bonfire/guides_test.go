package main

import (
	"encoding/csv"
	"flag"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/integrations/team"
)

func TestEmbeddedGuideCommandsParse(t *testing.T) {
	t.Setenv("BONFIRE_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	if err := os.WriteFile("test-results.txt", []byte("tests passed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	commands := regexp.MustCompile("`(bonfire [^`\\n]+)`")
	for _, guide := range []struct{ name, text string }{
		{"Smith", team.Keeper}, {"Leader", team.Leader}, {"Fire Keeper", team.FireKeeper},
	} {
		t.Run(guide.name, func(t *testing.T) {
			examples := commands.FindAllStringSubmatch(guide.text, -1)
			if len(examples) == 0 {
				t.Fatal("guide has no commands")
			}
			for _, example := range examples {
				// The guides show literal examples with double-quoted arguments.
				split := csv.NewReader(strings.NewReader(example[1]))
				split.Comma = ' '
				split.TrimLeadingSpace = true
				args, err := split.Read()
				if err != nil || len(args) < 2 || args[0] != "bonfire" {
					t.Errorf("invalid command %q: %v", example[1], err)
					continue
				}
				checkGuideCommand(t, example[1], args[1:])
			}
		})
	}
}

func checkGuideCommand(t *testing.T, example string, args []string) {
	t.Helper()
	var err error
	switch args[0] {
	case "project", "task", "handoff":
		_, _, err = buildLedger(args[0], args[1:])
	case "fleet":
		_, err = parseAgentFleetArgs(args[1:])
	case "share":
		err = shareCmd(args[1:])
	case "team":
		if len(args) < 2 || teamOps[args[1]] == nil {
			t.Errorf("unknown team command %q", example)
			return
		}
		if args[1] == "answer" {
			// Card resolution needs hub state. Validate the CLI arguments here.
			fs := flag.NewFlagSet("team answer", flag.ContinueOnError)
			fs.Bool("json", false, "")
			_, err = parseTeamAnswerArgs(fs, args[2:])
		} else {
			_, err = buildTeam(t, args[1], args[2:]...)
		}
	default:
		t.Errorf("unknown guide command %q", example)
		return
	}
	if err != nil {
		t.Errorf("%q: %v", example, err)
	}
}
