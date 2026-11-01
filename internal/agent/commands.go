package agent

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Command kinds (CommandOption.kind).
const (
	CommandBuiltin = "builtin"
	CommandCustom  = "custom"
	CommandSkill   = "skill"
)

// maxCommands bounds what a session offers.
const maxCommands = 200

// Builtin makes the list of an agent's own commands: name, description,
// name, description, …
func Builtin(pairs ...string) []*pb.CommandOption {
	var out []*pb.CommandOption
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, &pb.CommandOption{Name: pairs[i], Description: pairs[i+1], Kind: CommandBuiltin})
	}
	return out
}

// CommandFiles lists the Markdown files under dirs as commands: a file's
// path below its dir, without ".md", with ":" between directories
// ("frontend/lint.md" is "frontend:lint"), prefixed with prefix. Each
// one's description is its front matter's, else its first line.
func CommandFiles(prefix string, dirs ...string) []*pb.CommandOption {
	var out []*pb.CommandOption
	for _, dir := range dirs {
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".md") || len(out) >= maxCommands {
				return nil
			}
			rel, _ := filepath.Rel(dir, path)
			name := strings.ReplaceAll(strings.TrimSuffix(filepath.ToSlash(rel), ".md"), "/", ":")
			_, desc := frontMatter(path)
			out = append(out, &pb.CommandOption{Name: prefix + name, Description: desc, Kind: CommandCustom})
			return nil
		})
	}
	return out
}

// Skills lists the skills in dirs: each a directory with a SKILL.md, named
// by its front matter (else the directory).
func Skills(dirs ...string) []*pb.CommandOption {
	var out []*pb.CommandOption
	for _, dir := range dirs {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if !e.IsDir() || len(out) >= maxCommands {
				continue
			}
			name, desc := frontMatter(filepath.Join(dir, e.Name(), "SKILL.md"))
			if name == "" && desc == "" {
				continue
			}
			if name == "" {
				name = e.Name()
			}
			out = append(out, &pb.CommandOption{Name: name, Description: desc, Kind: CommandSkill})
		}
	}
	return out
}

// MergeCommands keeps the first of each name, in order.
func MergeCommands(lists ...[]*pb.CommandOption) []*pb.CommandOption {
	var out []*pb.CommandOption
	seen := map[string]bool{}
	for _, l := range lists {
		for _, c := range l {
			if !seen[c.Name] && len(out) < maxCommands {
				seen[c.Name] = true
				out = append(out, c)
			}
		}
	}
	return out
}

// frontMatter reads name and description from a Markdown file's front
// matter; without one, the description is its first line of text. Empty
// if the file cannot be read.
func frontMatter(path string) (name, desc string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	inFront := false
	for n := 0; sc.Scan() && n < 60; n++ {
		line := strings.TrimSpace(sc.Text())
		switch {
		case n == 0 && line == "---":
			inFront = true
		case inFront && line == "---":
			inFront = false
		case inFront:
			k, v, ok := strings.Cut(line, ":")
			v = strings.Trim(strings.TrimSpace(v), `"'`)
			if ok && k == "name" {
				name = v
			} else if ok && k == "description" {
				desc = v
			}
		case line != "" && desc == "":
			return name, Brief(strings.TrimLeft(line, "# "), 80)
		case desc != "":
			return name, Brief(desc, 80)
		}
	}
	return name, Brief(desc, 80)
}

// Home is the user's home directory, or "" when unknown.
func Home() string {
	h, _ := os.UserHomeDir()
	return h
}

// SortCommands puts builtin ones first, then the rest by name.
func SortCommands(cmds []*pb.CommandOption) {
	rank := map[string]int{CommandBuiltin: 0, CommandSkill: 1, CommandCustom: 2}
	slices.SortStableFunc(cmds, func(a, b *pb.CommandOption) int {
		if r := rank[a.Kind] - rank[b.Kind]; r != 0 || a.Kind == CommandBuiltin {
			return r
		}
		return strings.Compare(a.Name, b.Name)
	})
}
