package sandbox

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"time"
)

const (
	dockerWorkspaceMount         = defaultSandboxRoot
	dockerActiveMountScanTimeout = 30 * time.Second
)

type dockerInspectContainer struct {
	Mounts []struct {
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
	} `json:"Mounts"`
}

func activeDockerWorkspaceMounts(ctx context.Context) (map[string]bool, error) {
	out := make(map[string]bool)
	ctx, cancel := context.WithTimeout(ctx, dockerActiveMountScanTimeout)
	defer cancel()
	idsBytes, err := exec.CommandContext(ctx, "docker", "ps", "-q", "--filter", "label=fastclaw=sandbox").Output()
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(string(idsBytes))
	if len(ids) == 0 {
		return out, nil
	}
	args := append([]string{"inspect"}, ids...)
	data, err := exec.CommandContext(ctx, "docker", args...).Output()
	if err != nil {
		return nil, err
	}
	var containers []dockerInspectContainer
	if err := json.Unmarshal(data, &containers); err != nil {
		return nil, err
	}
	for _, container := range containers {
		for _, mount := range container.Mounts {
			if mount.Destination == dockerWorkspaceMount && mount.Source != "" {
				out[cleanPath(mount.Source)] = true
			}
		}
	}
	return out, nil
}
