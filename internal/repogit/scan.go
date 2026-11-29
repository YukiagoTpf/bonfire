package repogit

import (
	"context"
	"encoding/hex"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const commitLimit = 50

func defaultHead(ctx context.Context, root string) (string, error) {
	remote, _ := Run(ctx, root, "symbolic-ref", "-q", "refs/remotes/origin/HEAD")
	remote = strings.TrimSpace(remote)
	var refs []string
	if branch, ok := strings.CutPrefix(remote, "refs/remotes/origin/"); ok && branch != "" {
		refs = append(refs, "refs/heads/"+branch, remote)
	}
	refs = append(refs, "refs/heads/main", "refs/heads/master")
	var lastErr error
	for _, ref := range refs {
		out, err := Run(ctx, root, "rev-parse", "--verify", ref+"^{commit}")
		if err == nil {
			head := strings.TrimSpace(out)
			if !validCommitID(head) {
				return "", errors.New("invalid git head")
			}
			return head, nil
		}
		lastErr = err
	}
	return "", lastErr
}

// Scan returns the next oldest batch, not a tail that would skip older commits.
// A first sight or a rewritten lineage sets a baseline.
func Scan(ctx context.Context, root, last string) (string, []*pb.GitCommit, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	head, err := defaultHead(ctx, root)
	if err != nil {
		return last, nil, err
	}
	if !validCommitID(last) || last == head {
		return head, nil, nil
	}
	_, err = Run(ctx, root, "merge-base", "--is-ancestor", last, head)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return head, nil, nil
		}
		return last, nil, err
	}
	revision := last + ".." + head
	out, err := Run(ctx, root, "rev-list", "--first-parent", "--count", revision)
	if err != nil {
		return last, nil, err
	}
	count, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil || count < 0 {
		return last, nil, errors.New("invalid git commit count")
	}
	if count == 0 {
		return head, nil, nil
	}
	out, err = Run(ctx, root, "log", "--first-parent", "--reverse", "-z", "--no-show-signature", "--encoding=UTF-8",
		"--format=%H%x00%ct%x00%an%x00%s", "--skip="+strconv.Itoa(max(0, count-commitLimit)), "--max-count="+strconv.Itoa(commitLimit), revision)
	if err != nil {
		return last, nil, err
	}
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	if len(fields) != 4*min(count, commitLimit) {
		return last, nil, errors.New("invalid git log records")
	}
	commits := make([]*pb.GitCommit, 0, len(fields)/4)
	for i := 0; i < len(fields); i += 4 {
		at, err := strconv.ParseInt(fields[i+1], 10, 64)
		if err != nil || at < 0 || at > (1<<63-1)/1000 {
			return last, nil, errors.New("invalid git commit timestamp")
		}
		commits = append(commits, &pb.GitCommit{
			Id: fields[i], AtMs: at * 1000, Author: trimText(fields[i+2], 128), Subject: trimText(fields[i+3], 500),
		})
	}
	return commits[len(commits)-1].Id, commits, nil
}

func validCommitID(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func trimText(s string, limit int) string {
	s = strings.ToValidUTF8(s, "�")
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit])
}
