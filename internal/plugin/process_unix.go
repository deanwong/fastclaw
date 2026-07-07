//go:build !windows

package plugin

import (
	"os/exec"
	"syscall"
)

// setProcessGroup puts the plugin subprocess in its own process group so
// terminal SIGINT/SIGQUIT sent to the fastclaw foreground process group
// does not directly kill the plugin. Without this, Ctrl-C would bypass
// the JSON-RPC shutdown handshake and race the parent's cleanup path,
// leading to hangs where the parent waits on a pending Call whose
// response will never come.
func setProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}
