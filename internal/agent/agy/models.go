package agy

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

const maxModelOutput = 256 << 10

var modelID = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$")

func (*Adapter) NewSessionModels(ctx context.Context) ([]*pb.ModelOption, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "agy", "models")
	sysproc.HideWindow(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = stdout.Close() })
	defer stop()
	out, err := io.ReadAll(io.LimitReader(stdout, maxModelOutput+1))
	if err != nil || len(out) > maxModelOutput {
		cancel()
		_ = cmd.Wait()
		return nil, errors.New("could not read agy model list within its output limit")
	}
	if err := cmd.Wait(); err != nil {
		return nil, err
	}
	models := parseModels(string(out))
	if len(models) == 0 {
		return nil, errors.New("agy reported no models")
	}
	return models, nil
}

func parseModels(output string) []*pb.ModelOption {
	var models []*pb.ModelOption
	seen := make(map[string]bool)
	for line := range strings.SplitSeq(output, "\n") {
		id, display, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || !modelID.MatchString(id) || seen[id] || display == "" {
			continue
		}
		seen[id] = true
		// The model list advertises model IDs, including effort-specific
		// variants. It does not enumerate independent effort choices.
		models = append(models, &pb.ModelOption{Label: id, Description: display})
	}
	return models
}
