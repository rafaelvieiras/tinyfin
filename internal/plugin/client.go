package plugin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ClientConfig configures a host-side plugin process. Path is executed
// directly (never through a shell) with Args. Config is sent once in the
// initialize request; it is not visible in the process argument list.
type ClientConfig struct {
	Path            string
	Args            []string
	Env             []string // nil inherits the host environment
	Config          json.RawMessage
	ProtocolVersion int           // default ProtocolVersion
	InitTimeout     time.Duration // default 15s
	RestartBackoff  time.Duration // default 1s; capped at 30s
	Stderr          io.Writer     // default log.Writer()
}

// Info is the identity a plugin returns during initialize.
type Info struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Protocol int    `json:"protocol"`
}

const (
	defaultInitTimeout    = 15 * time.Second
	defaultRestartBackoff = time.Second
	maxRestartBackoff     = 30 * time.Second
	maxStderrTail         = 4096
)

// stderrWriteMu serializes forwarding plugin stderr into a shared writer
// (the server log). Each Client is otherwise independent.
var stderrWriteMu sync.Mutex

// Client is one configured plugin executable. It starts the process on
// construction, multiplexes concurrent Call requests, restarts a crashed
// process on a later call after a bounded delay, and owns the child until
// Close. Safe for concurrent use.
type Client struct {
	cfg         ClientConfig
	baseBackoff time.Duration

	startMu   sync.Mutex // serializes process start/initialize
	mu        sync.Mutex // guards sess, closed, info, nextStart, backoff, counters
	sess      *session
	closed    bool
	info      Info
	nextStart time.Time
	backoff   time.Duration
	started   bool
	startedAt time.Time
	restarts  int
	lastErr   string

	nextID atomic.Int64
}

// Status is a snapshot of the host client's process state.
type Status struct {
	Running   bool
	Info      Info
	Restarts  int
	LastError string
	StartedAt time.Time
}

// NewClient starts and initializes the configured plugin executable. It
// returns the handshake error unchanged when the plugin rejects the
// protocol or its config (a *Error with CodeIncompatibleProtocol or
// CodeInitializeFailed).
func NewClient(ctx context.Context, cfg ClientConfig) (*Client, error) {
	if cfg.Path == "" {
		return nil, errors.New("plugin: Path is required")
	}
	if cfg.ProtocolVersion == 0 {
		cfg.ProtocolVersion = ProtocolVersion
	}
	if cfg.InitTimeout < 0 {
		cfg.InitTimeout = 0
	}
	if cfg.InitTimeout == 0 {
		cfg.InitTimeout = defaultInitTimeout
	}
	if cfg.RestartBackoff == 0 {
		cfg.RestartBackoff = defaultRestartBackoff
	}
	if cfg.RestartBackoff < 0 {
		cfg.RestartBackoff = time.Millisecond
	}
	if cfg.Stderr == nil {
		cfg.Stderr = log.Writer()
	}
	if cfg.Env == nil {
		cfg.Env = os.Environ()
	}
	if len(cfg.Config) == 0 {
		cfg.Config = json.RawMessage("{}")
	}
	if !json.Valid(cfg.Config) {
		return nil, errors.New("plugin: Config is not valid JSON")
	}
	c := &Client{
		cfg:         cfg,
		baseBackoff: cfg.RestartBackoff,
		backoff:     cfg.RestartBackoff,
	}
	if err := c.ensureStarted(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

// Info returns the identity returned by the most recent successful
// initialize.
func (c *Client) Info() Info {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.info
}

// Call sends one JSON-RPC request and decodes its result into result when
// non-nil. A plugin crash or broken pipe returns *Error with CodeTransport;
// the context ending returns the context error promptly and sends cancel to
// the plugin. After Close it returns ErrClosed.
func (c *Client) Call(ctx context.Context, method string, params, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := c.ensureStarted(ctx); err != nil {
		return err
	}
	c.mu.Lock()
	s := c.sess
	c.mu.Unlock()
	if s == nil {
		return ErrClosed
	}
	err := s.call(ctx, method, params, result)
	if err != nil {
		var pe *Error
		if errors.As(err, &pe) && pe.Code == CodeTransport {
			c.noteTransportFailure(pe.Message)
		}
	} else {
		c.mu.Lock()
		c.lastErr = ""
		c.mu.Unlock()
	}
	return err
}

// Status returns the current process state: running while the child is
// alive, the last transport/startup error otherwise, the successful restart
// count and the last successful start time.
func (c *Client) Status() Status {
	c.mu.Lock()
	s := c.sess
	st := Status{
		Info:      c.info,
		Restarts:  c.restarts,
		LastError: c.lastErr,
		StartedAt: c.startedAt,
	}
	closed := c.closed
	c.mu.Unlock()
	if s != nil {
		if s.isAlive() {
			st.Running = true
			return st
		}
		if err := s.deadError(); err != nil && st.LastError == "" {
			st.LastError = err.Error()
		}
		return st
	}
	if closed && st.LastError == "" {
		st.LastError = "plugin is closed"
	}
	return st
}

// Restart stops the current child (if any) and starts and initializes a new
// one immediately with the same configuration, replacing the current
// session. In-flight calls fail with a transport error. After Close it
// returns ErrClosed.
func (c *Client) Restart(ctx context.Context) error {
	c.startMu.Lock()
	defer c.startMu.Unlock()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ErrClosed
	}
	old := c.sess
	c.sess = nil
	c.backoff = c.baseBackoff
	c.nextStart = time.Time{}
	c.mu.Unlock()
	if old != nil {
		old.closeGraceful()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.ensureStartedLocked(ctx)
}

func (c *Client) ensureStarted(ctx context.Context) error {
	c.startMu.Lock()
	defer c.startMu.Unlock()
	return c.ensureStartedLocked(ctx)
}

func (c *Client) ensureStartedLocked(ctx context.Context) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ErrClosed
	}
	if s := c.sess; s != nil && s.isAlive() {
		c.mu.Unlock()
		return nil
	}
	next := c.nextStart
	wait := c.backoff
	c.mu.Unlock()
	if !next.IsZero() && time.Now().Before(next) {
		return &Error{
			Code:    CodeTransport,
			Message: fmt.Sprintf("plugin restarting after a failure; retry in %s", time.Until(next).Round(time.Millisecond)),
		}
	}

	s, err := c.spawn()
	if err != nil {
		msg := "starting plugin: " + err.Error()
		c.noteStartFailure(wait, msg)
		return &Error{Code: CodeTransport, Message: msg}
	}
	initCtx, cancel := context.WithTimeout(ctx, c.cfg.InitTimeout)
	defer cancel()
	var res initializeResult
	if err := s.call(initCtx, "initialize", initializeParams{Protocol: c.cfg.ProtocolVersion, Config: c.cfg.Config}, &res); err != nil {
		s.kill()
		msg := err.Error()
		var pe *Error
		if errors.As(err, &pe) {
			if pe.Message != "" {
				msg = pe.Message
			}
			c.noteStartFailure(wait, msg)
			return pe
		}
		wrapped := "initializing plugin: " + msg
		c.noteStartFailure(wait, wrapped)
		return &Error{Code: CodeTransport, Message: wrapped}
	}
	if res.Protocol != c.cfg.ProtocolVersion {
		s.kill()
		msg := fmt.Sprintf("plugin negotiated protocol %d, want %d", res.Protocol, c.cfg.ProtocolVersion)
		c.noteStartFailure(wait, msg)
		return &Error{Code: CodeIncompatibleProtocol, Message: msg}
	}
	s.setInfo(Info{Name: res.Name, Version: res.Version, Protocol: res.Protocol})
	c.mu.Lock()
	c.sess = s
	c.info = s.getInfo()
	c.backoff = c.baseBackoff
	c.nextStart = time.Time{}
	if c.started {
		c.restarts++
	} else {
		c.started = true
	}
	c.startedAt = time.Now()
	c.lastErr = ""
	c.mu.Unlock()
	return nil
}

func (c *Client) noteStartFailure(wait time.Duration, msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if wait <= 0 {
		wait = defaultRestartBackoff
	}
	c.nextStart = time.Now().Add(wait)
	next := wait * 2
	if next > maxRestartBackoff {
		next = maxRestartBackoff
	}
	c.backoff = next
	c.lastErr = msg
}

func (c *Client) noteTransportFailure(msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.lastErr = msg
	if c.nextStart.IsZero() {
		c.nextStart = time.Now().Add(c.backoff)
		c.backoff = min(c.backoff*2, maxRestartBackoff)
	}
}

// Close shuts down the plugin process: it sends shutdown, closes stdin,
// waits up to two seconds and kills the child if it is still alive. It is
// idempotent; calls after it return nil.
func (c *Client) Close() error {
	c.startMu.Lock()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		c.startMu.Unlock()
		return nil
	}
	c.closed = true
	s := c.sess
	c.sess = nil
	c.mu.Unlock()
	c.startMu.Unlock()
	if s != nil {
		s.closeGraceful()
	}
	return nil
}

func (c *Client) spawn() (*session, error) {
	cmd := exec.Command(c.cfg.Path, c.cfg.Args...)
	cmd.Env = c.cfg.Env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, err
	}
	s := &session{
		cmd:     cmd,
		stdin:   stdin,
		nextID:  &c.nextID,
		pending: make(map[int64]chan callResult),
		alive:   true,
		done:    make(chan struct{}),
		tail:    newTail(maxStderrTail),
	}
	go s.readLoop(stdout)
	go s.stderrLoop(stderr, c.cfg.Stderr, c.cfg.Path)
	go s.waitLoop()
	return s, nil
}

type callResult struct {
	result json.RawMessage
	err    error
}

type session struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	nextID *atomic.Int64

	writeMu sync.Mutex
	mu      sync.Mutex
	pending map[int64]chan callResult
	alive   bool
	deadErr error
	done    chan struct{}
	once    sync.Once
	info    Info

	tail *tailBuffer
}

func (s *session) isAlive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.alive
}

func (s *session) deadError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deadErr
}

func (s *session) setInfo(info Info) {
	s.mu.Lock()
	s.info = info
	s.mu.Unlock()
}

func (s *session) getInfo() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.info
}

func (s *session) waitLoop() {
	err := s.cmd.Wait()
	reason := "plugin process exited"
	if err != nil {
		reason = "plugin process exited: " + err.Error()
	}
	s.fail(reason)
}

func (s *session) readLoop(r io.Reader) {
	dec := json.NewDecoder(r)
	for {
		var resp rpcResponse
		if err := dec.Decode(&resp); err != nil {
			if errors.Is(err, io.EOF) {
				s.fail("plugin closed stdout")
			} else {
				s.fail("reading plugin response: " + err.Error())
			}
			return
		}
		s.mu.Lock()
		ch := s.pending[resp.ID]
		delete(s.pending, resp.ID)
		s.mu.Unlock()
		if ch == nil {
			continue
		}
		if resp.Error != nil {
			ch <- callResult{err: resp.Error}
		} else {
			ch <- callResult{result: resp.Result}
		}
	}
}

func (s *session) stderrLoop(r io.Reader, dst io.Writer, path string) {
	name := filepath.Base(path)
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			s.tail.Write([]byte(line))
			if dst != nil {
				trimmed := strings.TrimRight(line, "\r\n")
				stderrWriteMu.Lock()
				_, _ = fmt.Fprintf(dst, "plugin %s: %s\n", name, trimmed)
				stderrWriteMu.Unlock()
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *session) fail(reason string) {
	s.once.Do(func() {
		s.mu.Lock()
		s.alive = false
		pending := s.pending
		s.pending = map[int64]chan callResult{}
		msg := reason
		if tail := strings.TrimSpace(s.tail.String()); tail != "" {
			msg += ": " + tail
		}
		err := &Error{Code: CodeTransport, Message: msg}
		s.deadErr = err
		s.mu.Unlock()
		close(s.done)
		for _, ch := range pending {
			select {
			case ch <- callResult{err: err}:
			default:
			}
		}
	})
}

func (s *session) writeMessage(raw []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	for len(raw) > 0 {
		n, err := s.stdin.Write(raw)
		if err != nil {
			return err
		}
		raw = raw[n:]
	}
	return nil
}

func (s *session) call(ctx context.Context, method string, params, result any) error {
	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		rawParams = b
	}
	id := s.nextID.Add(1)
	idCopy := id
	req, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: &idCopy, Method: method, Params: rawParams})
	if err != nil {
		return err
	}
	req = append(req, '\n')

	s.mu.Lock()
	if !s.alive {
		err := s.deadErr
		s.mu.Unlock()
		if err != nil {
			return err
		}
		return &Error{Code: CodeTransport, Message: "plugin is not running"}
	}
	ch := make(chan callResult, 1)
	s.pending[id] = ch
	s.mu.Unlock()

	if err := s.writeMessage(req); err != nil {
		s.removePending(id)
		s.fail("writing to plugin: " + err.Error())
		s.mu.Lock()
		err = s.deadErr
		s.mu.Unlock()
		return err
	}

	select {
	case res := <-ch:
		return finishCall(res, result)
	case <-ctx.Done():
		select {
		case res := <-ch:
			return finishCall(res, result)
		default:
		}
		s.removePending(id)
		_ = s.writeNotification("cancel", cancelParams{ID: id})
		return ctx.Err()
	}
}

func finishCall(res callResult, result any) error {
	if res.err != nil {
		return res.err
	}
	if result == nil {
		return nil
	}
	if len(res.result) == 0 {
		return nil
	}
	if err := json.Unmarshal(res.result, result); err != nil {
		return &Error{Code: CodeTransport, Message: "decoding plugin result: " + err.Error()}
	}
	return nil
}

func (s *session) removePending(id int64) {
	s.mu.Lock()
	delete(s.pending, id)
	s.mu.Unlock()
}

func (s *session) writeNotification(method string, params any) error {
	rawParams, err := json.Marshal(params)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(rpcRequest{JSONRPC: "2.0", Method: method, Params: rawParams})
	if err != nil {
		return err
	}
	return s.writeMessage(append(raw, '\n'))
}

func (s *session) kill() {
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	_ = s.stdin.Close()
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
	}
}

func (s *session) closeGraceful() {
	start := time.Now()
	if s.isAlive() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		var out struct{}
		_ = s.call(ctx, "shutdown", map[string]any{}, &out)
		cancel()
	}
	_ = s.stdin.Close()
	select {
	case <-s.done:
		return
	default:
	}
	if remaining := 2*time.Second - time.Since(start); remaining > 0 {
		select {
		case <-s.done:
			return
		case <-time.After(remaining):
		}
	}
	s.kill()
}

type tailBuffer struct {
	mu   sync.Mutex
	max  int
	data []byte
}

func newTail(max int) *tailBuffer { return &tailBuffer{max: max} }

func (t *tailBuffer) Write(p []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, p...)
	if len(t.data) > t.max {
		t.data = t.data[len(t.data)-t.max:]
	}
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.data)
}
