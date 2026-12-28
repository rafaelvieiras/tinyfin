package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type serverOptions struct {
	BinPath   string
	DataDir   string
	Addr      string
	FFmpeg    string
	FFprobe   string
	LogPath   string
	Secret    string // passed through the environment, never argv or output
	ExtraArgs []string
	ProbePath string // unauthenticated readiness endpoint, default /System/Info/Public
	Role      string // "api" or "worker"
}

type serverProcess struct {
	cmd     *exec.Cmd
	done    chan error
	baseURL string
	addr    string
	dataDir string
	logPath string
	logFile *os.File

	stopMu  sync.Mutex
	stopped bool
	stopErr error
}

func filterChildEnv(secret string) []string {
	var out []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "TINYFIN_") {
			continue
		}
		out = append(out, kv)
	}
	if secret != "" {
		out = append(out, "TINYFIN_TRANSCODE_SECRET="+secret)
	}
	return out
}

func startServer(ctx context.Context, opts serverOptions) (*serverProcess, error) {
	if err := os.MkdirAll(opts.DataDir, 0o755); err != nil {
		return nil, err
	}
	if opts.ProbePath == "" {
		opts.ProbePath = "/System/Info/Public"
	}
	logFile, err := os.Create(opts.LogPath)
	if err != nil {
		return nil, fmt.Errorf("create server log: %w", err)
	}

	var args []string
	switch opts.Role {
	case "worker":
		args = []string{
			"-transcode-worker",
			"-data", filepath.Join(opts.DataDir, "tinyfin.db"),
			"-transcode-worker-addr", opts.Addr,
			"-transcode-worker-id", "tfbench-worker",
			"-ffmpeg-path", opts.FFmpeg,
			"-ffprobe-path", opts.FFprobe,
		}
	default:
		args = []string{
			"-data", filepath.Join(opts.DataDir, "tinyfin.db"),
			"-addr", opts.Addr,
			"-no-quickconnect",
			"-ffmpeg-path", opts.FFmpeg,
			"-ffprobe-path", opts.FFprobe,
			"-discovery-addr=",
			"-web-dir", filepath.Join(opts.DataDir, "no-web"),
			"-tmdb-api-key=",
			"-metadata-plugin=",
			"-native-ui=false",
		}
	}
	args = append(args, opts.ExtraArgs...)

	cmd := exec.Command(opts.BinPath, args...)
	cmd.Dir = opts.DataDir
	cmd.Env = filterChildEnv(opts.Secret)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	configureProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("start %s process: %w", opts.Role, err)
	}
	p := &serverProcess{
		cmd:     cmd,
		done:    make(chan error, 1),
		baseURL: "http://" + opts.Addr,
		addr:    opts.Addr,
		dataDir: opts.DataDir,
		logPath: opts.LogPath,
		logFile: logFile,
	}
	go func() { p.done <- cmd.Wait() }()

	if err := waitServerReady(ctx, p, opts.ProbePath, 20*time.Second); err != nil {
		_ = p.stop(5 * time.Second)
		return nil, err
	}
	return p, nil
}

func waitServerReady(ctx context.Context, p *serverProcess, probePath string, timeout time.Duration) error {
	client := &http.Client{
		Timeout:   500 * time.Millisecond,
		Transport: &http.Transport{Proxy: nil},
	}
	deadline := time.Now().Add(timeout)
	url := p.baseURL + probePath
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-p.done:
			p.done <- err // preserve for stop
			tail := readLogTail(p.logPath, 400)
			return fmt.Errorf("server exited before ready: %v: %s", err, tail)
		default:
		}
		resp, err := client.Get(url)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		if time.Now().After(deadline) {
			tail := readLogTail(p.logPath, 400)
			return fmt.Errorf("server did not become ready within %s: %s", timeout, tail)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func readLogTail(path string, limit int) string {
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return ""
	}
	// Do not leak any configured token that might ever appear in a log line;
	// the caller applies the redactor again, this is only a byte bound.
	if len(data) > limit {
		data = data[len(data)-limit:]
	}
	return strings.TrimSpace(string(bytes.TrimSpace(data)))
}

func (p *serverProcess) stop(grace time.Duration) error {
	if p == nil {
		return nil
	}
	p.stopMu.Lock()
	defer p.stopMu.Unlock()
	if p.stopped {
		return p.stopErr
	}
	p.stopped = true
	p.stopErr = stopCommand(p.cmd, p.done, grace)
	if p.logFile != nil {
		_ = p.logFile.Close()
	}
	return p.stopErr
}

func (p *serverProcess) pid() int {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

func freeLoopbackAddr() (string, error) {
	// net.Listen("tcp", "127.0.0.1:0") asks the kernel for an unused port,
	// then closes it immediately before the server binds it.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr, nil
}
