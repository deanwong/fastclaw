package daemon

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"time"
)

const defaultStopTimeout = 30 * time.Second

func watchGatewayProcess(cmd *exec.Cmd, logWriter io.Writer) (chan error, chan struct{}, func()) {
	childErr := make(chan error, 1)
	childDone := make(chan struct{})
	wrapperStop := make(chan os.Signal, 1)
	notifyStopSignals(wrapperStop)

	go func() {
		select {
		case sig := <-wrapperStop:
			fmt.Fprintf(logWriter, "[daemon] received %s, forwarding shutdown to gateway pid %d\n", sig, cmd.Process.Pid)
		case <-childDone:
			return
		}
		if err := signalProcess(cmd.Process, "TERM"); err != nil {
			fmt.Fprintf(logWriter, "[daemon] forward shutdown failed: %v\n", err)
			return
		}
		stopTimeout := stopTimeout()
		if !waitProcessDone(childDone, stopTimeout) {
			fmt.Fprintf(logWriter, "[daemon] gateway did not stop within %s, killing\n", stopTimeout)
			if err := signalProcess(cmd.Process, "KILL"); err != nil {
				fmt.Fprintf(logWriter, "[daemon] kill gateway failed: %v\n", err)
			}
		}
	}()

	stopNotify := func() {
		signal.Stop(wrapperStop)
	}
	return childErr, childDone, stopNotify
}

func waitProcessDone(done <-chan struct{}, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

func stopTimeout() time.Duration {
	raw := strings.TrimSpace(os.Getenv("FASTCLAW_DAEMON_STOP_TIMEOUT_SEC"))
	if raw == "" {
		return defaultStopTimeout
	}
	sec, err := strconv.Atoi(raw)
	if err != nil || sec <= 0 {
		return defaultStopTimeout
	}
	return time.Duration(sec) * time.Second
}
