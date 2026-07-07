//go:build windows

package plugin

import (
	"os/exec"
	"syscall"
)

// setProcessGroup puts the plugin subprocess in its own process group
// so console Ctrl-C events do not directly kill it. See the doc on the
// unix variant for rationale.
func setProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= syscall.CREATE_NEW_PROCESS_GROUP
}
