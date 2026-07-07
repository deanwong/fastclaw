package plugin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"
)

// pluginStdoutMaxLine caps how large a single JSON-RPC frame from a
// plugin can be. Overrunning it is a hard error (the scanner returns
// bufio.ErrTooLong and the whole readLoop unwinds), so pick a size
// that comfortably fits realistic payloads: base64 media, big search
// result sets, long-tool arg dumps.
const pluginStdoutMaxLine = 16 * 1024 * 1024

// Process manages a plugin subprocess and its JSON-RPC communication.
type Process struct {
	manifest *Manifest
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	stdout   *bufio.Scanner
	stderr   io.ReadCloser

	// mu guards pending, onNotify, running, cancelFn. Kept separate from
	// writeMu so a slow stdin.Write can't stall response dispatch in the
	// readLoop (a plugin whose stdin buffer filled up could otherwise
	// deadlock the whole process).
	mu       sync.Mutex
	writeMu  sync.Mutex
	nextID   atomic.Int64
	pending  map[int]chan *Response
	onNotify func(Notification)
	running  bool
	cancelFn context.CancelFunc

	stopOnce sync.Once
}

// NewProcess creates a new plugin process from a manifest.
func NewProcess(m *Manifest) *Process {
	p := &Process{
		manifest: m,
		pending:  make(map[int]chan *Response),
	}
	p.nextID.Store(1)
	return p
}

// SetNotifyHandler sets the handler for notifications from the plugin.
func (p *Process) SetNotifyHandler(fn func(Notification)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.onNotify = fn
}

// Start launches the plugin subprocess.
func (p *Process) Start(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.running {
		return nil
	}

	childCtx, cancel := context.WithCancel(ctx)
	p.cancelFn = cancel

	parts := []string(p.manifest.Command)
	if len(parts) == 0 {
		cancel()
		return fmt.Errorf("plugin %s: empty command", p.manifest.ID)
	}

	cmd := exec.CommandContext(childCtx, parts[0], parts[1:]...)
	cmd.Dir = p.manifest.Dir
	// Put the plugin in its own process group so terminal Ctrl-C sent
	// to fastclaw does not directly signal the plugin — shutdown must
	// go through the JSON-RPC handshake in Stop().
	setProcessGroup(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return fmt.Errorf("plugin %s: stdin pipe: %w", p.manifest.ID, err)
	}

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return fmt.Errorf("plugin %s: stdout pipe: %w", p.manifest.ID, err)
	}

	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return fmt.Errorf("plugin %s: stderr pipe: %w", p.manifest.ID, err)
	}

	if err := cmd.Start(); err != nil {
		cancel()
		return fmt.Errorf("plugin %s: start: %w", p.manifest.ID, err)
	}

	p.cmd = cmd
	p.stdin = stdin
	p.stdout = bufio.NewScanner(stdoutPipe)
	// 16 MB per line: large enough that a plugin returning a full page
	// of search results or a base64-encoded audio chunk stays inside
	// the frame. The previous 1 MB ceiling silently truncated big
	// responses — see docs/plugin/plugin-review.md §2.4.
	p.stdout.Buffer(make([]byte, 0, 64*1024), pluginStdoutMaxLine)
	p.stderr = stderrPipe
	p.running = true

	// Read stdout for JSON-RPC messages
	go p.readLoop()
	// Log stderr
	go p.logStderr()

	return nil
}

// Call sends a JSON-RPC request and waits for the response.
func (p *Process) Call(ctx context.Context, method string, params interface{}) (json.RawMessage, error) {
	id := int(p.nextID.Add(1))

	req, err := newRequest(method, params, id)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	ch := make(chan *Response, 1)
	p.mu.Lock()
	if !p.running {
		p.mu.Unlock()
		return nil, fmt.Errorf("plugin %s: not running", p.manifest.ID)
	}
	p.pending[id] = ch
	stdin := p.stdin
	p.mu.Unlock()

	defer func() {
		p.mu.Lock()
		delete(p.pending, id)
		p.mu.Unlock()
	}()

	data, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	data = append(data, '\n')

	p.writeMu.Lock()
	_, err = stdin.Write(data)
	p.writeMu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("plugin %s: write: %w", p.manifest.ID, err)
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case resp := <-ch:
		if resp.Error != nil {
			return nil, resp.Error
		}
		return resp.Result, nil
	}
}

// Notify sends a JSON-RPC notification (no response expected) to the plugin.
func (p *Process) Notify(method string, params interface{}) error {
	req, err := newRequest(method, params, 0)
	if err != nil {
		return fmt.Errorf("marshal notification: %w", err)
	}
	// Notifications have no ID in JSON-RPC 2.0; we use a minimal struct.
	notif := struct {
		JSONRPC string          `json:"jsonrpc"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params,omitempty"`
	}{
		JSONRPC: "2.0",
		Method:  method,
		Params:  req.Params,
	}

	data, err := json.Marshal(notif)
	if err != nil {
		return err
	}
	data = append(data, '\n')

	p.mu.Lock()
	if !p.running {
		p.mu.Unlock()
		return fmt.Errorf("plugin %s: not running", p.manifest.ID)
	}
	stdin := p.stdin
	p.mu.Unlock()

	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	_, err = stdin.Write(data)
	return err
}

// Stop gracefully shuts down the plugin process. Safe to call multiple
// times; subsequent calls are no-ops.
func (p *Process) Stop(timeout time.Duration) {
	p.stopOnce.Do(func() {
		p.stopInternal(timeout)
	})
}

func (p *Process) stopInternal(timeout time.Duration) {
	p.mu.Lock()
	if !p.running {
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()

	// Try graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	_, _ = p.Call(ctx, MethodShutdown, nil)

	p.mu.Lock()
	p.running = false
	if p.cancelFn != nil {
		p.cancelFn()
	}
	// Close stdin to signal EOF to the child
	if p.stdin != nil {
		p.stdin.Close()
	}
	p.mu.Unlock()

	// Wait for process exit with timeout
	done := make(chan struct{})
	go func() {
		if p.cmd != nil && p.cmd.Process != nil {
			p.cmd.Wait()
		}
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(timeout):
		if p.cmd != nil && p.cmd.Process != nil {
			p.cmd.Process.Kill()
		}
	}

	// Cancel any pending calls. Non-blocking send: the response channel
	// has capacity 1 and may already hold a late response, so a naked
	// send would deadlock Stop.
	p.mu.Lock()
	for id, ch := range p.pending {
		select {
		case ch <- &Response{Error: &RPCError{Code: -1, Message: "plugin stopped"}}:
		default:
		}
		delete(p.pending, id)
	}
	p.mu.Unlock()
}

// IsRunning returns whether the process is alive.
func (p *Process) IsRunning() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.running
}

func (p *Process) readLoop() {
	defer func() {
		// Fail any in-flight Calls when the plugin exits (crash, kill,
		// or clean EOF). Without this, callers block forever on their
		// response channel unless they set their own timeout.
		p.mu.Lock()
		p.running = false
		for id, ch := range p.pending {
			select {
			case ch <- &Response{Error: &RPCError{Code: -1, Message: "plugin exited"}}:
			default:
			}
			delete(p.pending, id)
		}
		p.mu.Unlock()
	}()

	for p.stdout.Scan() {
		line := p.stdout.Bytes()
		if len(line) == 0 {
			continue
		}

		// Try to parse as response (has "id" field)
		var msg struct {
			ID     *int            `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *RPCError       `json:"error"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(line, &msg); err != nil {
			slog.Warn("plugin: invalid JSON from stdout", "plugin", p.manifest.ID, "line", string(line))
			continue
		}

		if msg.ID != nil {
			// It's a response
			p.mu.Lock()
			ch, ok := p.pending[*msg.ID]
			p.mu.Unlock()
			if ok {
				select {
				case ch <- &Response{
					JSONRPC: "2.0",
					Result:  msg.Result,
					Error:   msg.Error,
					ID:      *msg.ID,
				}:
				default:
					// Caller already unblocked (ctx cancelled) — drop.
				}
			}
		} else if msg.Method != "" {
			// It's a notification
			p.mu.Lock()
			fn := p.onNotify
			p.mu.Unlock()
			if fn != nil {
				fn(Notification{
					JSONRPC: "2.0",
					Method:  msg.Method,
					Params:  msg.Params,
				})
			}
		}
	}

	if err := p.stdout.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			// Silent truncation is worse than a loud failure here —
			// the plugin's response is discarded and any in-flight
			// Call will hang until ctx expires. Log at error level so
			// operators can raise pluginStdoutMaxLine or investigate
			// why the plugin is emitting >16 MB frames.
			slog.Error("plugin: stdout frame exceeded max line size, subprocess reader halted",
				"plugin", p.manifest.ID,
				"maxBytes", pluginStdoutMaxLine)
		} else {
			slog.Debug("plugin stdout closed", "plugin", p.manifest.ID, "error", err)
		}
	}
}

func (p *Process) logStderr() {
	scanner := bufio.NewScanner(p.stderr)
	for scanner.Scan() {
		slog.Info("plugin stderr", "plugin", p.manifest.ID, "line", scanner.Text())
	}
}
