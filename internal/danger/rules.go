package danger

import (
	"regexp"
	"strings"
)

// Reasons, for the card (docs/ui-guidelines.md 6.4).
const (
	reasonRm          = "会递归或强制删除文件"
	reasonRmBroad     = "会删除整个目录下的文件"
	reasonBulkDelete  = "会批量删除文件"
	reasonDeleteTool  = "会删除文件"
	reasonAgentWarned = "agent 提醒这一步改不回来"
	reasonForcePush   = "会强制推送，覆盖远端的提交"
	reasonPushDelete  = "会删除远端的分支或标签"
	reasonDiscard     = "会丢弃没提交的改动"
	reasonGitClean    = "会删除没被 git 跟踪的文件"
	reasonBranchForce = "会强制删除分支，没合并的提交会丢"
	reasonStash       = "会删除暂存（stash）的改动"
	reasonReflog      = "会清掉找回提交用的记录（reflog）"
	reasonHistory     = "会改写仓库的提交历史"
	reasonDD          = "会用 dd 直接覆盖目标"
	reasonDisk        = "会格式化磁盘或改分区"
	reasonShred       = "会彻底抹掉文件，无法恢复"
	reasonTruncate    = "会清空文件内容"
	reasonChmod       = "会递归改动大片目录的权限或所有者"
	reasonKillAll     = "会结束所有进程"
	reasonKillMany    = "会按名字结束一批进程"
	reasonPower       = "会关机或重启电脑"
	reasonSQL         = "会删除数据库里的数据"
	reasonDocker      = "会删除容器、镜像或数据卷"
	reasonKube        = "会删除 Kubernetes 里的资源"
	reasonHelm        = "会卸载 Helm 发布的服务"
	reasonDestroy     = "会销毁云上的资源"
	reasonBucket      = "会删除云存储里的文件"
	reasonRepo        = "会删除 GitHub 仓库"
	reasonCrontab     = "会删除所有定时任务"
	reasonRsync       = "会删掉目标里多出来的文件"
	reasonPipeShell   = "会下载脚本直接运行"
	reasonEtc         = "会改动 /etc 里的系统配置"
	reasonSSH         = "会改动 ~/.ssh 里的密钥或配置"
	reasonDevice      = "会直接写磁盘设备"
)

func command(cmd string, depth int) Verdict {
	if depth > maxDepth || strings.TrimSpace(cmd) == "" {
		return Verdict{}
	}
	segs := parse(cmd)
	for i, s := range segs {
		if v := runSeg(s, segs[:i], depth, i); v.Destructive {
			return v
		}
	}
	if v := sqlInText(segs, cmd); v.Destructive {
		return v
	}
	return Verdict{}
}

// runSeg classifies one simple command; before are the commands ahead of
// it on the line, for pipes.
func runSeg(s *seg, before []*seg, depth, _ int) Verdict {
	for _, sub := range s.subs {
		if v := command(sub, depth+1); v.Destructive {
			return v
		}
	}
	for _, rd := range s.redirs {
		if writes(rd.op) {
			if r := writeTarget(rd.target); r != "" {
				return yes(r)
			}
		}
	}
	name, args, viaXargs := strip(s.words)
	if name == "" {
		return Verdict{}
	}
	if v := rule(name, args, viaXargs, s, depth); v.Destructive {
		return v
	}
	if s.pipeIn && readsStdin(name, args) && downloaderBefore(before) {
		return yes(reasonPipeShell)
	}
	if isInterpreter(name) || name == "eval" || name == "source" || name == "." || name == "iex" || name == "invoke-expression" {
		for _, sub := range s.subs {
			if n, _, _ := firstCommand(sub); isDownloader(n) {
				return yes(reasonPipeShell)
			}
		}
	}
	return Verdict{}
}

// readsStdin: the interpreter runs the script piped into it, as sh does
// with no -c and python with no arguments.
func readsStdin(name string, args []string) bool {
	switch {
	case name == "iex" || name == "invoke-expression":
		return true
	case isShellName(name):
		_, ok := shellScript(args)
		return !ok && (len(args) == 0 || strings.HasPrefix(args[0], "-"))
	case isInterpreter(name):
		return len(args) == 0 || args[0] == "-"
	}
	return false
}

func firstCommand(cmd string) (string, []string, bool) {
	for _, s := range parse(cmd) {
		if n, a, x := strip(s.words); n != "" {
			return n, a, x
		}
	}
	return "", nil, false
}

// downloaderBefore: the pipe into this command starts at curl or wget.
func downloaderBefore(before []*seg) bool {
	for j := len(before) - 1; j >= 0; j-- {
		if n, _, _ := strip(before[j].words); isDownloader(n) {
			return true
		}
		if !before[j].pipeIn {
			return false
		}
	}
	return false
}

func isDownloader(n string) bool {
	switch n {
	case "curl", "wget", "fetch", "http", "https", "xh", "iwr", "irm", "invoke-webrequest", "invoke-restmethod":
		return true
	}
	return false
}

func isShellName(n string) bool {
	switch n {
	case "sh", "bash", "zsh", "dash", "ksh", "mksh", "ash", "fish", "busybox":
		return true
	}
	return false
}

func isInterpreter(n string) bool {
	if isShellName(n) {
		return true
	}
	switch n {
	case "python", "python3", "perl", "ruby", "node", "pwsh", "powershell":
		return true
	}
	return false
}

// rule holds the per-command checks.
func rule(name string, args []string, viaXargs bool, s *seg, depth int) Verdict {
	if strings.HasPrefix(name, "mkfs") || strings.HasPrefix(name, "newfs") {
		return yes(reasonDisk)
	}
	switch name {
	case "rm":
		return rmRule(args, viaXargs)
	case "unlink":
		if r := anySensitive(args); r != "" {
			return yes(r)
		}
	case "rmdir", "rd", "del", "erase", "remove-item", "ri":
		return winDelete(name, args, viaXargs)
	case "find":
		return findRule(args, depth)
	case "git":
		return gitRule(args)
	case "dd":
		for _, a := range args {
			if strings.HasPrefix(a, "of=") {
				return yes(reasonDD)
			}
		}
	case "fdisk", "sfdisk", "gdisk", "sgdisk", "cfdisk", "parted", "wipefs", "mkswap", "mke2fs", "format-volume", "clear-disk", "initialize-disk", "diskpart":
		return yes(reasonDisk)
	case "diskutil":
		for _, a := range args {
			a = strings.ToLower(a)
			if strings.HasPrefix(a, "erase") || a == "partitiondisk" || a == "zerodisk" || a == "randomdisk" || a == "secureerase" || a == "reformat" || a == "deletecontainer" || a == "deletevolume" {
				return yes(reasonDisk)
			}
		}
	case "shred", "srm", "wipe":
		return yes(reasonShred)
	case "truncate":
		for i, a := range args {
			v := ""
			switch {
			case a == "-s" || a == "--size":
				if i+1 < len(args) {
					v = args[i+1]
				}
			case strings.HasPrefix(a, "--size="):
				v = strings.TrimPrefix(a, "--size=")
			case strings.HasPrefix(a, "-s"):
				v = strings.TrimPrefix(a, "-s")
			}
			if v != "" && strings.TrimLeft(strings.TrimRight(v, "KMGTPEZYkmgtpezyBb"), "0") == "" {
				return yes(reasonTruncate)
			}
		}
	case "chmod", "chown", "chgrp":
		if hasShort(args, 'R') || hasFlag(args, "--recursive") {
			for _, a := range args {
				if broad(a) {
					return yes(reasonChmod)
				}
			}
		}
	case "kill":
		return killRule(args)
	case "pkill", "killall", "killall5", "taskkill", "stop-process":
		return yes(reasonKillMany)
	case "shutdown", "reboot", "halt", "poweroff", "stop-computer", "restart-computer":
		return yes(reasonPower)
	case "systemctl", "loginctl":
		for _, a := range args {
			switch a {
			case "reboot", "poweroff", "halt", "kexec", "soft-reboot":
				return yes(reasonPower)
			}
		}
	case "init", "telinit":
		if len(args) > 0 && (args[0] == "0" || args[0] == "6") {
			return yes(reasonPower)
		}
	case "launchctl":
		if len(args) > 0 && args[0] == "reboot" {
			return yes(reasonPower)
		}
	case "dropdb":
		return yes(reasonSQL)
	case "mysqladmin":
		if hasWord(args, "drop") {
			return yes(reasonSQL)
		}
	case "redis-cli", "valkey-cli":
		for _, a := range args {
			if l := strings.ToLower(a); l == "flushall" || l == "flushdb" {
				return yes(reasonSQL)
			}
		}
	case "rails", "rake":
		for _, a := range args {
			if a == "db:drop" || a == "db:reset" || a == "db:schema:load" {
				return yes(reasonSQL)
			}
		}
	case "prisma":
		if hasWord(args, "migrate") && hasWord(args, "reset") || hasFlag(args, "--force-reset") {
			return yes(reasonSQL)
		}
	case "docker", "podman", "nerdctl":
		return dockerRule(args)
	case "docker-compose", "podman-compose":
		return composeRule(args)
	case "kubectl", "oc", "k3s":
		if hasWord(args, "delete") {
			return yes(reasonKube)
		}
	case "helm":
		if w := firstWord(args); w == "uninstall" || w == "delete" || w == "del" || w == "un" {
			return yes(reasonHelm)
		}
	case "terraform", "tofu", "terragrunt":
		if hasWord(args, "destroy") || hasWord(args, "apply") && (hasFlag(args, "-destroy") || hasFlag(args, "--destroy")) {
			return yes(reasonDestroy)
		}
	case "pulumi", "cdk", "cdktf", "sst", "serverless", "sls":
		if hasWord(args, "destroy") || hasWord(args, "remove") && (name == "serverless" || name == "sls") {
			return yes(reasonDestroy)
		}
	case "aws":
		if hasWord(args, "s3") && (hasWord(args, "rm") && hasFlag(args, "--recursive") || hasWord(args, "rb") && hasFlag(args, "--force")) {
			return yes(reasonBucket)
		}
	case "gsutil", "gcloud":
		if hasWord(args, "rm") && (hasShort(args, 'r') || hasShort(args, 'R') || hasFlag(args, "--recursive")) || hasWord(args, "rb") {
			return yes(reasonBucket)
		}
	case "gh":
		if len(args) >= 2 && args[0] == "repo" && args[1] == "delete" {
			return yes(reasonRepo)
		}
	case "crontab":
		if hasShort(args, 'r') {
			return yes(reasonCrontab)
		}
	case "rsync":
		for _, a := range args {
			if strings.HasPrefix(a, "--delete") || a == "--remove-source-files" {
				return yes(reasonRsync)
			}
		}
		if r := writeTarget(lastPlain(args)); r != "" {
			return yes(r)
		}
	case "cp", "install", "ln", "scp":
		if r := destination(args); r != "" {
			return yes(r)
		}
	case "mv", "move", "move-item":
		if r := anySensitive(args); r != "" {
			return yes(r)
		}
	case "tee", "tee-object", "out-file", "set-content", "add-content":
		if r := anySensitive(args); r != "" {
			return yes(r)
		}
	case "sed", "gsed", "perl":
		if inPlace(args) {
			if r := anySensitive(args); r != "" {
				return yes(r)
			}
		}
	case "curl", "wget":
		for i, a := range args {
			if (a == "-o" || a == "-O" || a == "--output" || a == "--output-document") && i+1 < len(args) {
				if r := writeTarget(args[i+1]); r != "" {
					return yes(r)
				}
			}
		}
	case "eval":
		return command(strings.Join(args, " "), depth+1)
	case "ssh":
		return command(sshRemote(args), depth+1)
	case "cmd":
		for i, a := range args {
			if l := strings.ToLower(a); l == "/c" || l == "/k" {
				return command(strings.Join(args[i+1:], " "), depth+1)
			}
		}
	case "powershell", "pwsh":
		for i, a := range args {
			if l := strings.ToLower(a); len(l) >= 2 && strings.HasPrefix("-command", l) {
				return command(strings.Join(args[i+1:], " "), depth+1)
			}
		}
	}
	if isShellName(name) {
		for _, h := range s.heredocs {
			if v := command(h, depth+1); v.Destructive {
				return v
			}
		}
		if script, ok := shellScript(args); ok {
			return command(script, depth+1)
		}
	}
	return Verdict{}
}

// rmRule: rm with -r or -f, rm of a whole directory, rm fed by xargs.
func rmRule(args []string, viaXargs bool) Verdict {
	paths := false
	for _, a := range args {
		switch {
		case a == "--":
			paths = true
		case !paths && (a == "--recursive" || a == "--force"):
			return yes(reasonRm)
		case !paths && strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && len(a) > 1:
			if strings.ContainsAny(a[1:], "rRf") {
				return yes(reasonRm)
			}
		default:
			if wholeDir(a) {
				return yes(reasonRmBroad)
			}
			if r := sensitive(a); r != "" {
				return yes(r)
			}
		}
	}
	if viaXargs {
		return yes(reasonBulkDelete)
	}
	return Verdict{}
}

// winDelete: cmd's rd /s and del /s, PowerShell's Remove-Item -Recurse or
// -Force (parameters may be shortened).
func winDelete(name string, args []string, viaXargs bool) Verdict {
	for _, a := range args {
		l := strings.ToLower(a)
		switch {
		case l == "/s":
			return yes(reasonRm)
		case len(l) >= 2 && strings.HasPrefix("-recurse", l):
			return yes(reasonRm)
		case len(l) >= 3 && strings.HasPrefix("-force", l):
			return yes(reasonRm)
		case (name == "del" || name == "erase" || name == "remove-item" || name == "ri") && (l == "*" || l == "*.*" || wholeDir(a)):
			return yes(reasonRmBroad)
		}
		if r := sensitive(a); r != "" && name != "rmdir" && name != "rd" {
			return yes(r)
		}
	}
	if viaXargs && name != "rmdir" {
		return yes(reasonBulkDelete)
	}
	return Verdict{}
}

// findRule: find -delete, or find -exec running something destructive (any
// rm counts: it runs on every match).
func findRule(args []string, depth int) Verdict {
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-delete":
			return yes(reasonBulkDelete)
		case "-exec", "-execdir", "-ok", "-okdir":
			j := i + 1
			for j < len(args) && args[j] != ";" && args[j] != "+" {
				j++
			}
			sub := args[i+1 : j]
			if n, _, _ := strip(sub); n == "rm" || n == "shred" || n == "unlink" || n == "rmdir" {
				return yes(reasonBulkDelete)
			}
			if v := runSeg(&seg{words: sub}, nil, depth+1, 0); v.Destructive {
				return v
			}
			i = j
		}
	}
	return Verdict{}
}

// gitRule: the git commands that lose work or rewrite what others see.
func gitRule(args []string) Verdict {
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		switch args[i] {
		case "-C", "-c", "--git-dir", "--work-tree", "--namespace", "--exec-path", "--config-env":
			i++
		}
		i++
	}
	if i >= len(args) {
		return Verdict{}
	}
	sub, rest := args[i], args[i+1:]
	switch sub {
	case "push":
		pos := 0
		for _, a := range rest {
			switch {
			case a == "--force" || strings.HasPrefix(a, "--force-with-lease") || a == "--mirror":
				return yes(reasonForcePush)
			case a == "--delete" || a == "--prune":
				return yes(reasonPushDelete)
			case strings.HasPrefix(a, "--"):
			case strings.HasPrefix(a, "-") && len(a) > 1:
				if strings.ContainsRune(a[1:], 'f') {
					return yes(reasonForcePush)
				}
				if strings.ContainsRune(a[1:], 'd') {
					return yes(reasonPushDelete)
				}
			default:
				pos++
				if pos > 1 { // a refspec, after the remote
					if strings.HasPrefix(a, "+") {
						return yes(reasonForcePush)
					}
					if strings.HasPrefix(a, ":") {
						return yes(reasonPushDelete)
					}
				}
			}
		}
	case "reset":
		if hasWord(rest, "--hard") {
			return yes(reasonDiscard)
		}
	case "clean":
		if (hasShort(rest, 'f') || hasFlag(rest, "--force")) && !hasShort(rest, 'n') && !hasFlag(rest, "--dry-run") {
			return yes(reasonGitClean)
		}
	case "checkout":
		if hasShort(rest, 'f') || hasFlag(rest, "--force") {
			return yes(reasonDiscard)
		}
		for k, a := range rest {
			if a == "." || a == "--" && k+1 < len(rest) {
				return yes(reasonDiscard)
			}
		}
	case "restore":
		staged := hasShort(rest, 'S') || hasFlag(rest, "--staged")
		worktree := hasShort(rest, 'W') || hasFlag(rest, "--worktree")
		if staged && !worktree {
			return Verdict{}
		}
		for _, a := range rest {
			if !strings.HasPrefix(a, "-") {
				return yes(reasonDiscard)
			}
		}
	case "switch":
		if hasShort(rest, 'f') || hasFlag(rest, "--force") || hasFlag(rest, "--discard-changes") {
			return yes(reasonDiscard)
		}
	case "branch":
		del := hasShort(rest, 'd') || hasFlag(rest, "--delete")
		if hasShort(rest, 'D') || del && (hasShort(rest, 'f') || hasFlag(rest, "--force")) {
			return yes(reasonBranchForce)
		}
	case "stash":
		if w := firstWord(rest); w == "drop" || w == "clear" {
			return yes(reasonStash)
		}
	case "reflog":
		if w := firstWord(rest); w == "expire" || w == "delete" {
			return yes(reasonReflog)
		}
	case "gc":
		if hasFlag(rest, "--prune=now") || hasFlag(rest, "--prune=all") {
			return yes(reasonReflog)
		}
	case "filter-branch", "filter-repo":
		return yes(reasonHistory)
	case "rm":
		if hasShort(rest, 'f') || hasFlag(rest, "--force") {
			return yes(reasonDiscard)
		}
	}
	return Verdict{}
}

func killRule(args []string) Verdict {
	var pids []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			pids = append(pids, args[i+1:]...)
			i = len(args)
		case a == "-s" || a == "-n":
			i++
		case a == "-l" || a == "-L":
			return Verdict{}
		case i == 0 && strings.HasPrefix(a, "-"):
			// the signal
		default:
			pids = append(pids, a)
		}
	}
	for _, p := range pids {
		if p == "-1" || p == "0" {
			return yes(reasonKillAll)
		}
	}
	return Verdict{}
}

func dockerRule(args []string) Verdict {
	var words []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			if len(words) == 0 && (a == "-H" || a == "--host" || a == "--context" || a == "-c" || a == "--config" || a == "-l" || a == "--log-level") {
				i++
			}
			continue
		}
		words = append(words, a)
	}
	if len(words) == 0 {
		return Verdict{}
	}
	force := hasShort(args, 'f') || hasFlag(args, "--force")
	switch words[0] {
	case "system":
		if len(words) > 1 && words[1] == "prune" {
			return yes(reasonDocker)
		}
	case "volume":
		if len(words) > 1 && (words[1] == "rm" || words[1] == "prune" || words[1] == "remove") {
			return yes(reasonDocker)
		}
	case "rm", "rmi":
		if force {
			return yes(reasonDocker)
		}
	case "container", "image":
		if len(words) > 1 && (words[1] == "rm" || words[1] == "remove") && force || len(words) > 1 && words[1] == "prune" && words[0] == "image" && (hasShort(args, 'a') || hasFlag(args, "--all")) {
			return yes(reasonDocker)
		}
	case "compose":
		return composeRule(args[1:])
	}
	return Verdict{}
}

func composeRule(args []string) Verdict {
	if hasWord(args, "down") && (hasShort(args, 'v') || hasFlag(args, "--volumes")) {
		return yes(reasonDocker)
	}
	return Verdict{}
}

// sqlClients read SQL; what they run may be anywhere on the line (an
// argument, a heredoc, an echo piped in).
var sqlClients = map[string]bool{
	"psql": true, "mysql": true, "mariadb": true, "sqlite3": true, "sqlite": true, "sqlcmd": true,
	"clickhouse": true, "clickhouse-client": true, "cockroach": true, "duckdb": true, "usql": true,
	"pgcli": true, "mycli": true, "litecli": true, "mongo": true, "mongosh": true, "cqlsh": true,
	"snowsql": true, "bq": true, "trino": true, "presto": true,
}

var sqlRe = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bdrop\s+(database|schema|table|keyspace|collection)\b`),
	regexp.MustCompile(`(?i)\btruncate\s+(table\s+)?["\x60\w]`),
	regexp.MustCompile(`(?i)\bdelete\s+from\s+["\x60\w.]+\s*(;|$|["'])`),
	regexp.MustCompile(`(?i)\.dropDatabase\(|\.drop\(\)|\.deleteMany\(\s*\{\s*\}\s*\)`),
}

func sqlInText(segs []*seg, full string) Verdict {
	client := false
	var text []string
	for _, s := range segs {
		if n, _, _ := strip(s.words); sqlClients[n] {
			client = true
		}
		text = append(text, s.heredocs...)
	}
	if !client {
		return Verdict{}
	}
	text = append(text, full)
	for _, t := range text {
		for _, re := range sqlRe {
			if re.MatchString(t) {
				return yes(reasonSQL)
			}
		}
	}
	return Verdict{}
}

// shellScript finds the script of sh -c 'script' (also -lc, -ec ...).
func shellScript(args []string) (string, bool) {
	for i, a := range args {
		if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsRune(a[1:], 'c') {
			for _, b := range args[i+1:] {
				if !strings.HasPrefix(b, "-") {
					return b, true
				}
			}
			return "", false
		}
		if !strings.HasPrefix(a, "-") {
			return "", false // a script file
		}
	}
	return "", false
}

// sshRemote is the command ssh runs on the other end.
func sshRemote(args []string) string {
	withArg := "bcDEeFIiJLlmOoPpQRSWw"
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			i++
			if i < len(args) {
				return strings.Join(args[i+1:], " ")
			}
			return ""
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			if len(a) == 2 && strings.ContainsRune(withArg, rune(a[1])) {
				i++
			}
			continue
		}
		return strings.Join(args[i+1:], " ")
	}
	return ""
}

func writes(op string) bool {
	switch op {
	case ">", ">>", ">|", "&>", "&>>", ">&":
		return true
	}
	return false
}

// writeTarget: why writing to this file is destructive, or "".
func writeTarget(p string) string {
	if r := sensitive(p); r != "" {
		return r
	}
	for _, d := range []string{"/dev/sd", "/dev/hd", "/dev/vd", "/dev/xvd", "/dev/nvme", "/dev/disk", "/dev/rdisk", "/dev/mmcblk", `\\.\physicaldrive`} {
		if strings.HasPrefix(strings.ToLower(p), d) {
			return reasonDevice
		}
	}
	return ""
}

// sensitive: the path is system configuration or SSH keys.
func sensitive(p string) string {
	p = strings.Trim(p, `"'`)
	switch {
	case p == "/etc" || strings.HasPrefix(p, "/etc/") || strings.HasPrefix(p, "/private/etc/"):
		return reasonEtc
	case p == "~/.ssh" || strings.HasPrefix(p, "~/.ssh/") || strings.HasSuffix(p, "/.ssh") || strings.Contains(p, "/.ssh/"):
		return reasonSSH
	}
	return ""
}

func anySensitive(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			if r := writeTarget(a); r != "" {
				return r
			}
		}
	}
	return ""
}

// destination is the target of cp, install, ln: -t DIR, or the last path.
func destination(args []string) string {
	for i, a := range args {
		if (a == "-t" || a == "--target-directory") && i+1 < len(args) {
			return writeTarget(args[i+1])
		}
		if v, ok := strings.CutPrefix(a, "--target-directory="); ok {
			return writeTarget(v)
		}
	}
	return writeTarget(lastPlain(args))
}

func lastPlain(args []string) string {
	for i := len(args) - 1; i >= 0; i-- {
		if !strings.HasPrefix(args[i], "-") {
			return args[i]
		}
	}
	return ""
}

func inPlace(args []string) bool {
	for _, a := range args {
		if strings.HasPrefix(a, "--in-place") || strings.HasPrefix(a, "-i") || strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsRune(a, 'i') && len(a) <= 4 {
			return true
		}
	}
	return false
}

// wholeDir: the path is a whole tree people do not mean to empty.
func wholeDir(p string) bool {
	if p == "" {
		return false
	}
	switch strings.TrimRight(p, "/") {
	case "", "~", "*", ".", "..", "./*", "../*", "~/*", "$HOME", "${HOME}", "$HOME/*", "${HOME}/*", "/*", "C:", `C:\`, `C:\*`:
		return true
	}
	return false
}

// broad: a path whose whole tree changing permissions breaks a system or a
// home directory.
func broad(p string) bool {
	p = strings.Trim(p, `"'`)
	if p == "/" || wholeDir(p) && p != "." && p != "./*" && p != "*" {
		return true
	}
	if !strings.HasPrefix(p, "/") {
		return strings.HasPrefix(p, "~/.ssh")
	}
	parts := strings.Split(strings.Trim(p, "/"), "/")
	switch parts[0] {
	case "bin", "boot", "dev", "etc", "lib", "lib64", "opt", "private", "proc", "sbin", "sys", "System", "Library", "Applications", "usr", "var", "root":
		return true
	case "home", "Users":
		return len(parts) <= 2
	}
	return false
}

func hasFlag(args []string, f string) bool {
	for _, a := range args {
		if a == f {
			return true
		}
	}
	return false
}

func hasWord(args []string, w string) bool { return hasFlag(args, w) }

// hasShort: a single-dash option group has the letter, as -rf has f.
func hasShort(args []string, c rune) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && len(a) > 1 && strings.ContainsRune(a[1:], c) {
			return true
		}
	}
	return false
}

func firstWord(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}
