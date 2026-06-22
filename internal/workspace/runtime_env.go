package workspace

import (
	"os"
	"strings"
)

const (
	envFastclawNodeID     = "FASTCLAW_NODE_ID"
	envFastclawMasterNode = "FASTCLAW_MASTER_NODE_ID"
)

func resolvedNodeID() string {
	if v := strings.TrimSpace(os.Getenv(envFastclawNodeID)); v != "" {
		return v
	}
	host, err := os.Hostname()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(host)
}

func isMasterNode() bool {
	master := strings.TrimSpace(os.Getenv(envFastclawMasterNode))
	if master == "" {
		return false
	}
	return resolvedNodeID() == master
}
