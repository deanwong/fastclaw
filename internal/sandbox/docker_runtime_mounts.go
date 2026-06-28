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
	ID      string `json:"Id"`
	Name    string `json:"Name"`
	Created string `json:"Created"`
	Config  struct {
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	Mounts []struct {
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
	} `json:"Mounts"`
}

func activeDockerWorkspaceMounts(ctx context.Context) (map[string]bool, error) {
	out := make(map[string]bool)
	containers, err := inspectFastclawSandboxContainers(ctx)
	if err != nil {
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

func activeDockerWorkspaceMountContainers(ctx context.Context, workspace string) ([]dockerInspectContainer, error) {
	workspace = cleanPath(workspace)
	if workspace == "" {
		return nil, nil
	}
	containers, err := inspectFastclawSandboxContainers(ctx)
	if err != nil {
		return nil, err
	}
	matches := make([]dockerInspectContainer, 0)
	for _, container := range containers {
		for _, mount := range container.Mounts {
			if mount.Destination == dockerWorkspaceMount && cleanPath(mount.Source) == workspace {
				matches = append(matches, container)
				break
			}
		}
	}
	return matches, nil
}

func inspectFastclawSandboxContainers(ctx context.Context) ([]dockerInspectContainer, error) {
	ctx, cancel := context.WithTimeout(ctx, dockerActiveMountScanTimeout)
	defer cancel()
	idsBytes, err := exec.CommandContext(ctx, "docker", "ps", "-q", "--filter", "label=fastclaw=sandbox").Output()
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(string(idsBytes))
	if len(ids) == 0 {
		return nil, nil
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
	return containers, nil
}
