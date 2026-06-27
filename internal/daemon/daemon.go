package daemon

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

const (
	defaultLogRotateMaxBytes = 50 * 1024 * 1024
	defaultLogRotateBackups  = 5
)

// Paths returns the daemon directory paths under the runtime root.
func Paths() (pidFile, logFile, logDir string, err error) {
	home, err := config.RuntimeRootDir()
	if err != nil {
		return "", "", "", err
	}
	pidFile = resolvePIDFile(home)
	logFile = resolveLogFile(home)
	logDir = filepath.Dir(logFile)
	return
}

// Status represents the current daemon state.
type Status struct {
	Running bool
	PID     int
	Uptime  time.Duration
}

// GetStatus checks if the daemon is running.
func GetStatus() (*Status, error) {
	pidFile, _, _, err := Paths()
	if err != nil {
		return nil, err
	}

	pid, err := readPID(pidFile)
	if err != nil {
		return &Status{Running: false}, nil
	}

	if !isProcessAlive(pid) {
		// Stale PID file
		os.Remove(pidFile)
		return &Status{Running: false}, nil
	}

	// Estimate uptime from PID file mtime
	info, err := os.Stat(pidFile)
	var uptime time.Duration
	if err == nil {
		uptime = time.Since(info.ModTime())
	}

	return &Status{Running: true, PID: pid, Uptime: uptime}, nil
}

// Start launches the gateway as a background daemon with auto-restart.
func Start(port int) error {
	st, _ := GetStatus()
	if st != nil && st.Running {
		return fmt.Errorf("daemon already running (PID %d)", st.PID)
	}

	pidFile, logFile, logDir, err := Paths()
	if err != nil {
		return err
	}

	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return fmt.Errorf("create log dir: %w", err)
	}

	// Find our own binary
	bin, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find executable: %w", err)
	}
	bin, _ = filepath.EvalSymlinks(bin)

	// Open log file for stdout/stderr
	lf, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("open log file: %w", err)
	}

	// Launch the daemon wrapper process
	args := []string{"daemon", "__run", "--port", strconv.Itoa(port)}
	cmd := exec.Command(bin, args...)
	cmd.Stdout = lf
	cmd.Stderr = lf
	setSysProcAttr(cmd) // platform-specific detach

	if err := cmd.Start(); err != nil {
		lf.Close()
		return fmt.Errorf("start daemon: %w", err)
	}

	// Write PID file
	if err := writePID(pidFile, cmd.Process.Pid); err != nil {
		lf.Close()
		return fmt.Errorf("write PID file: %w", err)
	}

	lf.Close()

	fmt.Printf("Daemon started (PID %d)\n", cmd.Process.Pid)
	fmt.Printf("Logs: %s\n", logFile)
	return nil
}

// RunLoop is the daemon wrapper that auto-restarts the gateway on crash.
// This is called internally by 'daemon __run'.
func RunLoop(port int) error {
	pidFile, logFile, _, err := Paths()
	if err != nil {
		return err
	}

	// Write our own PID (the wrapper)
	if err := writePID(pidFile, os.Getpid()); err != nil {
		return err
	}
	defer os.Remove(pidFile)

	bin, err := os.Executable()
	if err != nil {
		return err
	}
	bin, _ = filepath.EvalSymlinks(bin)

	const maxRestarts = 10
	const maxBackoff = 30 * time.Second
	const stableThreshold = 60 * time.Second

	maxBytes, maxBackups := loadLogRotationConfig()
	logWriter, err := newRotatingFileWriter(logFile, maxBytes, maxBackups)
	if err != nil {
		return fmt.Errorf("open rotating log file: %w", err)
	}
	defer logWriter.Close()

	consecutiveCrashes := 0
	backoff := time.Second

	for {
		startTime := time.Now()

		fmt.Fprintf(logWriter, "[daemon] starting gateway (port %d) at %s\n", port, startTime.Format(time.RFC3339))

		cmd := exec.Command(bin, "gateway", "--port", strconv.Itoa(port))
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return fmt.Errorf("gateway stdout pipe: %w", err)
		}
		stderr, err := cmd.StderrPipe()
		if err != nil {
			return fmt.Errorf("gateway stderr pipe: %w", err)
		}

		if err := cmd.Start(); err != nil {
			return fmt.Errorf("start gateway: %w", err)
		}
		childErr, childDone, stopNotifyDone := watchGatewayProcess(cmd, logWriter)

		copyDone := make(chan error, 2)
		go func() { _, cErr := io.Copy(logWriter, stdout); copyDone <- cErr }()
		go func() { _, cErr := io.Copy(logWriter, stderr); copyDone <- cErr }()

		go func() {
			childErr <- cmd.Wait()
			close(childDone)
		}()
		err = <-childErr
		stopNotifyDone()
		for i := 0; i < 2; i++ {
			if copyErr := <-copyDone; copyErr != nil {
				fmt.Fprintf(logWriter, "[daemon] log stream error: %v\n", copyErr)
			}
		}

		elapsed := time.Since(startTime)

		if err == nil {
			// Clean exit
			fmt.Fprintf(logWriter, "[daemon] gateway exited cleanly\n")
			return nil
		}

		// Check if we were signaled to stop
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			if isCleanShutdown(exitErr) {
				fmt.Fprintln(logWriter, "[daemon] gateway received shutdown signal, stopping")
				return nil
			}
		}

		// Gateway crashed
		if elapsed >= stableThreshold {
			// Was stable long enough, reset backoff
			consecutiveCrashes = 0
			backoff = time.Second
		}

		consecutiveCrashes++
		if consecutiveCrashes >= maxRestarts {
			return fmt.Errorf("gateway crashed %d consecutive times, giving up", maxRestarts)
		}

		fmt.Fprintf(logWriter, "[daemon] gateway crashed after %s (attempt %d/%d), restarting in %s\n",
			elapsed.Round(time.Second), consecutiveCrashes, maxRestarts, backoff)

		time.Sleep(backoff)

		// Exponential backoff: 1s, 2s, 4s, 8s, 16s, 30s, 30s...
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

// Stop sends SIGTERM to the daemon, waits up to the stop timeout, then SIGKILL.
func Stop() error {
	pidFile, _, _, err := Paths()
	if err != nil {
		return err
	}

	pid, err := readPID(pidFile)
	if err != nil {
		return fmt.Errorf("daemon not running (no PID file)")
	}

	if !isProcessAlive(pid) {
		os.Remove(pidFile)
		return fmt.Errorf("daemon not running (stale PID file, cleaned up)")
	}

	proc, err := os.FindProcess(pid)
	if err != nil {
		return fmt.Errorf("find process %d: %w", pid, err)
	}

	// Send SIGTERM
	if err := signalProcess(proc, "TERM"); err != nil {
		return fmt.Errorf("signal process %d: %w", pid, err)
	}
	fmt.Printf("Sent SIGTERM to daemon (PID %d)\n", pid)

	timeout := stopTimeout()
	started := time.Now()
	deadline := started.Add(timeout)
	for time.Now().Before(deadline) {
		if !isProcessAlive(pid) {
			os.Remove(pidFile)
			fmt.Printf("Daemon stopped gracefully (PID %d, elapsed %s)\n", pid, time.Since(started).Round(time.Millisecond))
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}

	// Force kill
	fmt.Printf("Daemon PID %d did not exit within %s, sending SIGKILL\n", pid, timeout)
	if err := signalProcess(proc, "KILL"); err != nil {
		// Might have already died
		if !isProcessAlive(pid) {
			os.Remove(pidFile)
			fmt.Printf("Daemon stopped during kill escalation (PID %d, elapsed %s)\n", pid, time.Since(started).Round(time.Millisecond))
			return nil
		}
		return fmt.Errorf("kill process %d: %w", pid, err)
	}

	os.Remove(pidFile)
	fmt.Printf("Daemon killed (PID %d, elapsed %s)\n", pid, time.Since(started).Round(time.Millisecond))
	return nil
}

// WritePIDFile writes the current process PID. Called from runGateway.
func WritePIDFile() error {
	pidFile, _, _, err := Paths()
	if err != nil {
		return err
	}
	return writePID(pidFile, os.Getpid())
}

// RemovePIDFile removes the PID file. Called on clean shutdown.
func RemovePIDFile() {
	pidFile, _, _, _ := Paths()
	if pidFile != "" {
		os.Remove(pidFile)
	}
}

// SignalReload asks the gateway running at pid to reload its in-memory
// caches without restarting. On Unix this is SIGHUP; on Windows it
// returns an error and callers print a "restart it" hint instead.
func SignalReload(pid int) error {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return signalProcess(proc, "RELOAD")
}

func writePID(path string, pid int) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// Atomic write via temp file
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strconv.Itoa(pid)), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readPID(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(data)))
}

func isProcessAlive(pid int) bool {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	// Signal 0 checks if process exists without actually signaling
	err = signalProcess(proc, "CHECK")
	return err == nil
}

func resolveLogFile(base string) string {
	if v := strings.TrimSpace(os.Getenv("FASTCLAW_LOG_FILE")); v != "" {
		return filepath.Clean(os.ExpandEnv(v))
	}
	return filepath.Join(base, "logs", "gateway.log")
}

func resolvePIDFile(base string) string {
	if v := strings.TrimSpace(os.Getenv("FASTCLAW_PID_FILE")); v != "" {
		return filepath.Clean(os.ExpandEnv(v))
	}
	return filepath.Join(base, "fastclaw.pid")
}
