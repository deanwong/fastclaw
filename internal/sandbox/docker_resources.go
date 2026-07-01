package sandbox

import "strings"

const (
	defaultDockerSandboxCPU    = "0.5"
	defaultDockerSandboxMemory = "256m"
)

func dockerSandboxResourceLimit(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return value
}

func dockerSandboxPolicyLimits(policy *Policy) (string, string) {
	if policy == nil {
		return defaultDockerSandboxCPU, defaultDockerSandboxMemory
	}
	return dockerSandboxResourceLimit(policy.MaxCPU, defaultDockerSandboxCPU),
		dockerSandboxResourceLimit(policy.MaxMemory, defaultDockerSandboxMemory)
}
