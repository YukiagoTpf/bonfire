package danger

import "strings"

// A rough shell reader: enough of POSIX shell (and of what PowerShell and
// cmd share with it) to find the commands a line runs. It is not a shell:
// it never expands anything, and it errs on the side of seeing a command.

// redir is one redirection: its operator and its target word.
type redir struct {
	op, target string
}

// seg is one simple command: its words, redirections, the command
// substitutions written inside it, and the heredocs or here-strings fed to it.
type seg struct {
	words    []string
	redirs   []redir
	subs     []string
	heredocs []string
	// pipeIn: the command before it pipes into it.
	pipeIn bool
	// stdin: the literal text piped in (echo '...' | sh), when known.
	stdin    string
	hasStdin bool
}

func (s *seg) empty() bool {
	return len(s.words) == 0 && len(s.redirs) == 0 && len(s.subs) == 0 && len(s.heredocs) == 0
}

// parse splits a command line into simple commands. win reads it as
// PowerShell or cmd would: a backslash is a plain character (C:\dir\"
// ends its quotes), and a backtick escapes the next one, a line end too.
func parse(src string, win bool) []*seg {
	r := []rune(src)
	var segs []*seg
	cur := &seg{}
	var word strings.Builder
	have := false // a word is being built, maybe empty ('')
	redirOp := "" // a redirection waiting for its target
	type pendingDoc struct {
		delim string
		to    *seg
	}
	var docs []pendingDoc

	flush := func() {
		if !have {
			return
		}
		w := word.String()
		word.Reset()
		have = false
		switch {
		case redirOp == "<<<":
			cur.heredocs = append(cur.heredocs, w)
		case strings.HasPrefix(redirOp, "<<"):
			docs = append(docs, pendingDoc{w, cur})
		case redirOp != "":
			cur.redirs = append(cur.redirs, redir{redirOp, w})
		default:
			cur.words = append(cur.words, w)
		}
		redirOp = ""
	}
	end := func(pipe bool) {
		flush()
		if !cur.empty() {
			segs = append(segs, cur)
		}
		cur = &seg{pipeIn: pipe}
	}

	for i := 0; i < len(r); i++ {
		c := r[i]
		next := rune(0)
		if i+1 < len(r) {
			next = r[i+1]
		}
		switch {
		case c == '\n':
			end(false)
			// Heredoc bodies start on the next line.
			for _, d := range docs {
				var body []string
				for i+1 < len(r) {
					j := i + 1
					k := j
					for k < len(r) && r[k] != '\n' {
						k++
					}
					line := string(r[j:k])
					i = k
					if strings.TrimSpace(line) == d.delim {
						break
					}
					body = append(body, line)
				}
				d.to.heredocs = append(d.to.heredocs, strings.Join(body, "\n"))
			}
			docs = nil
		case c == ' ' || c == '\t' || c == '\r':
			flush()
		case c == '#' && !have:
			for i+1 < len(r) && r[i+1] != '\n' {
				i++
			}
		case c == '\'':
			have = true
			for i++; i < len(r) && r[i] != '\''; i++ {
				word.WriteRune(r[i])
			}
		case c == '"':
			have = true
			for i++; i < len(r) && r[i] != '"'; i++ {
				switch {
				case !win && r[i] == '\\' && i+1 < len(r) && strings.ContainsRune("$`\"\\\n", r[i+1]):
					i++
					if r[i] != '\n' {
						word.WriteRune(r[i])
					}
				case win && r[i] == '`' && i+1 < len(r):
					i++
					if r[i] != '\n' {
						word.WriteRune(r[i])
					}
				case r[i] == '$' && i+1 < len(r) && r[i+1] == '(':
					inner, j := readParen(r, i+2)
					cur.subs = append(cur.subs, inner)
					word.WriteString("$(" + inner + ")")
					i = j
				case !win && r[i] == '`':
					inner, j := readBacktick(r, i+1)
					cur.subs = append(cur.subs, inner)
					word.WriteString("`" + inner + "`")
					i = j
				default:
					word.WriteRune(r[i])
				}
			}
		case win && c == '`':
			// PowerShell's escape; before a line end, a continuation.
			if next == '\r' && i+2 < len(r) && r[i+2] == '\n' {
				i++
				next = '\n'
			}
			if next != 0 {
				if next != '\n' {
					have = true
					word.WriteRune(next)
				}
				i++
			}
		case win && c == '\\':
			have = true
			word.WriteRune(c)
		case c == '\\':
			if next == '\n' {
				i++
				continue
			}
			if next != 0 {
				have = true
				word.WriteRune(next)
				i++
			}
		case c == '$' && next == '(':
			inner, j := readParen(r, i+2)
			cur.subs = append(cur.subs, inner)
			have = true
			word.WriteString("$(" + inner + ")")
			i = j
		case c == '`':
			inner, j := readBacktick(r, i+1)
			cur.subs = append(cur.subs, inner)
			have = true
			word.WriteString("`" + inner + "`")
			i = j
		case (c == '<' || c == '>') && next == '(' && !have:
			inner, j := readParen(r, i+2)
			cur.subs = append(cur.subs, inner)
			have = true
			word.WriteString(string(c) + "(" + inner + ")")
			i = j
		case c == ';':
			if next == ';' {
				i++
			}
			end(false)
		case c == '&':
			switch next {
			case '&':
				i++
				end(false)
			case '>':
				flush()
				i++
				redirOp = "&>"
				if i+1 < len(r) && r[i+1] == '>' {
					i++
					redirOp = "&>>"
				}
			default:
				end(false)
			}
		case c == '|':
			switch next {
			case '|':
				i++
				end(false)
			case '&':
				i++
				end(true)
			default:
				end(true)
			}
		case c == '(' && (have || len(cur.words) > 0):
			// Inside a command: PowerShell's (subexpression), or a
			// function's (): read what is inside as a command too.
			inner, j := readParen(r, i+1)
			cur.subs = append(cur.subs, inner)
			have = true
			word.WriteString("(" + inner + ")")
			i = j
		case c == '(' || c == ')':
			end(false)
		case c == '>' || c == '<':
			// A word of digits right before is the file descriptor.
			if have && isDigits(word.String()) {
				word.Reset()
				have = false
			} else {
				flush()
			}
			op := string(c)
			for i+1 < len(r) && strings.ContainsRune("<>|&-", r[i+1]) && len(op) < 3 {
				if r[i+1] == '-' && op != "<<" {
					break
				}
				op += string(r[i+1])
				i++
			}
			redirOp = op
		default:
			have = true
			word.WriteRune(c)
		}
	}
	end(false)
	// Heredocs without a final newline: whatever is left is lost; fine.
	return segs
}

// readParen reads up to the parenthesis closing one opened just before
// start, skipping quoted text; it returns what is inside and the index of
// the closing parenthesis.
func readParen(r []rune, start int) (string, int) {
	depth := 1
	i := start
	for ; i < len(r); i++ {
		switch r[i] {
		case '\\':
			i++
		case '\'':
			for i++; i < len(r) && r[i] != '\''; i++ {
			}
		case '"':
			for i++; i < len(r) && r[i] != '"'; i++ {
				if r[i] == '\\' {
					i++
				}
			}
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return string(r[start:i]), i
			}
		}
	}
	return string(r[start:min(i, len(r))]), len(r)
}

func readBacktick(r []rune, start int) (string, int) {
	i := start
	for ; i < len(r) && r[i] != '`'; i++ {
		if r[i] == '\\' {
			i++
		}
	}
	return string(r[start:min(i, len(r))]), i
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// base is a command word as a name: no directory, no leading backslash
// (which only skips aliases), lower case, no ".exe".
func base(w string) string {
	w = strings.TrimLeft(w, "\\")
	if i := strings.LastIndexAny(w, `/\`); i >= 0 {
		w = w[i+1:]
	}
	w = strings.ToLower(w)
	return strings.TrimSuffix(w, ".exe")
}

func isAssign(w string) bool {
	i := strings.IndexByte(w, '=')
	if i <= 0 {
		return false
	}
	for j, c := range w[:i] {
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || j > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// strip skips what only runs the real command (sudo, env, time, xargs,
// shell keywords...) and returns its name and arguments. viaXargs: the
// command runs once per line of its input.
func strip(words []string) (name string, args []string, viaXargs bool) {
	i := 0
	// skipFlags skips options, and the value of the ones in withArg.
	skipFlags := func(withArg ...string) {
		for i < len(words) && strings.HasPrefix(words[i], "-") && words[i] != "-" {
			w := words[i]
			i++
			if w == "--" {
				return
			}
			for _, a := range withArg {
				if w == a {
					i++
					break
				}
			}
		}
	}
	for i < len(words) {
		w := words[i]
		if isAssign(w) {
			i++
			continue
		}
		// A function definition: f() { body; } runs its body here.
		if (strings.HasSuffix(w, "()") || strings.HasSuffix(w, "(){")) && len(w) > 2 {
			i++
			continue
		}
		if i+1 < len(words) && words[i+1] == "()" {
			i += 2
			continue
		}
		n := base(w)
		switch n {
		case "function":
			i += 2 // the keyword and the name
			continue
		case "env":
			i++
			for i < len(words) && (strings.HasPrefix(words[i], "-") || isAssign(words[i])) {
				a := words[i]
				// -S splits one argument into the command and its words.
				if s, ok := splitString(a, words, i); ok {
					words = append(strings.Fields(s.text), words[s.next:]...)
					i = 0
					break
				}
				i++
				if a == "--" {
					break
				}
				if a == "-u" || a == "-C" || a == "-P" || a == "--unset" || a == "--chdir" {
					i++
				}
			}
			continue
		case "wsl":
			i++
			skipFlags("-d", "-u", "--cd", "--distribution", "--user", "--shell-type")
			continue
		}
		switch n {
		case "sudo", "doas", "run0":
			i++
			skipFlags("-u", "-g", "-C", "-D", "-h", "-p", "-r", "-t", "-U", "-T", "-R")
		case "time", "nohup", "builtin", "exec", "noglob", "nocorrect", "chronic", "unbuffer", "caffeinate", "stdbuf", "then", "do", "else", "elif", "if", "while", "until", "!", "{", "}":
			i++
			skipFlags("-a", "-w", "-t")
		case "command":
			if i+1 < len(words) && (words[i+1] == "-v" || words[i+1] == "-V") {
				return "", nil, viaXargs
			}
			i++
			skipFlags()
		case "nice", "ionice":
			i++
			skipFlags("-n", "-c", "-p", "--adjustment")
		case "timeout", "gtimeout":
			i++
			skipFlags("-s", "-k", "--signal", "--kill-after")
			if i < len(words) {
				i++ // the duration
			}
		case "npx", "bunx":
			i++
			skipFlags("-p", "--package")
		case "watch":
			i++
			skipFlags("-n", "--interval", "-d")
		case "xargs", "gxargs":
			viaXargs = true
			i++
			skipFlags("-I", "-n", "-P", "-L", "-s", "-d", "-a", "-E", "-e", "--max-args", "--max-procs", "--delimiter", "--arg-file")
		default:
			return n, words[i+1:], viaXargs
		}
	}
	return "", nil, viaXargs
}

type split struct {
	text string
	next int
}

// splitString reads env's -S STRING, -SSTRING and --split-string=STRING.
func splitString(a string, words []string, i int) (split, bool) {
	switch {
	case a == "-S" || a == "--split-string":
		if i+1 < len(words) {
			return split{words[i+1], i + 2}, true
		}
	case strings.HasPrefix(a, "--split-string="):
		return split{strings.TrimPrefix(a, "--split-string="), i + 1}, true
	case strings.HasPrefix(a, "-S"):
		return split{a[2:], i + 1}, true
	}
	return split{}, false
}
