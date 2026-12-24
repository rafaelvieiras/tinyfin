package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

// Handler answers protocol requests other than the built-in initialize and
// shutdown methods. params and the returned value are encoded as JSON.
type Handler interface {
	Handle(ctx context.Context, method string, params json.RawMessage) (any, error)
}

// HandlerFunc adapts a function to Handler.
type HandlerFunc func(ctx context.Context, method string, params json.RawMessage) (any, error)

func (f HandlerFunc) Handle(ctx context.Context, method string, params json.RawMessage) (any, error) {
	return f(ctx, method, params)
}

// ServeConfig describes the plugin side. Configure runs once on initialize
// with the host-supplied config; Handler serves every other method. Stdin and
// Stdout default to os.Stdin/os.Stdout, allowing direct pipe tests.
type ServeConfig struct {
	Name      string
	Version   string
	Configure func(ctx context.Context, config json.RawMessage) error
	Handler   Handler
	Stdin     io.Reader
	Stdout    io.Writer
}

type initializeParams struct {
	Protocol int             `json:"protocol"`
	Config   json.RawMessage `json:"config,omitempty"`
}

type initializeResult struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Protocol int    `json:"protocol"`
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

type cancelParams struct {
	ID int64 `json:"id"`
}

// Serve runs the plugin protocol on stdin/stdout until context cancellation,
// stdin EOF or a shutdown request. It returns nil on a clean stop and a
// non-nil error only for a transport/setup fault; a handler error is answered
// as a JSON-RPC error and does not stop Serve.
func Serve(ctx context.Context, cfg ServeConfig) error {
	if cfg.Handler == nil {
		return errors.New("plugin: ServeConfig.Handler is required")
	}
	in := cfg.Stdin
	if in == nil {
		in = os.Stdin
	}
	out := cfg.Stdout
	if out == nil {
		out = os.Stdout
	}

	var writeMu sync.Mutex
	write := func(msg rpcResponse) error {
		raw, err := json.Marshal(msg)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		_, err = out.Write(append(raw, '\n'))
		return err
	}
	var sendResult func(id int64, result any) error
	var sendError func(id int64, err error) error
	sendError = func(id int64, err error) error {
		var pe *Error
		if !errors.As(err, &pe) || pe == nil {
			pe = &Error{Code: CodeInternalError, Message: err.Error()}
		}
		return write(rpcResponse{JSONRPC: "2.0", ID: id, Error: pe})
	}
	sendResult = func(id int64, result any) error {
		raw := json.RawMessage("null")
		if result != nil {
			var err error
			raw, err = json.Marshal(result)
			if err != nil {
				return sendError(id, &Error{Code: CodeInternalError, Message: "encoding result: " + err.Error()})
			}
		}
		return write(rpcResponse{JSONRPC: "2.0", ID: id, Result: raw})
	}

	serveCtx, cancelServe := context.WithCancel(ctx)
	defer cancelServe()

	var (
		stateMu     sync.Mutex
		initialized bool
		cancels     = map[int64]context.CancelFunc{}
		wg          sync.WaitGroup
	)
	cancelAll := func() {
		stateMu.Lock()
		for id, cancel := range cancels {
			cancel()
			delete(cancels, id)
		}
		stateMu.Unlock()
	}

	dec := json.NewDecoder(in)
	for {
		var req rpcRequest
		if err := dec.Decode(&req); err != nil {
			cancelAll()
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("plugin: decoding request: %w", err)
		}
		if req.JSONRPC != "2.0" || req.Method == "" {
			if req.ID != nil {
				_ = sendError(*req.ID, &Error{Code: CodeInvalidRequest, Message: "invalid JSON-RPC request"})
			}
			continue
		}

		switch req.Method {
		case "initialize":
			if req.ID == nil {
				continue
			}
			stateMu.Lock()
			already := initialized
			stateMu.Unlock()
			if already {
				_ = sendError(*req.ID, &Error{Code: CodeInitializeFailed, Message: "already initialized"})
				continue
			}
			var p initializeParams
			if err := json.Unmarshal(req.Params, &p); err != nil {
				_ = sendError(*req.ID, &Error{Code: CodeInvalidParams, Message: err.Error()})
				continue
			}
			if p.Protocol != ProtocolVersion {
				_ = sendError(*req.ID, &Error{
					Code:    CodeIncompatibleProtocol,
					Message: fmt.Sprintf("unsupported protocol %d (want %d)", p.Protocol, ProtocolVersion),
				})
				continue
			}
			if cfg.Configure != nil {
				if err := cfg.Configure(serveCtx, p.Config); err != nil {
					_ = sendError(*req.ID, &Error{Code: CodeInitializeFailed, Message: err.Error()})
					continue
				}
			}
			stateMu.Lock()
			initialized = true
			stateMu.Unlock()
			_ = sendResult(*req.ID, initializeResult{Name: cfg.Name, Version: cfg.Version, Protocol: ProtocolVersion})
		default:
			if req.ID == nil {
				continue
			}
			stateMu.Lock()
			ready := initialized
			stateMu.Unlock()
			if !ready {
				_ = sendError(*req.ID, &Error{Code: CodeInitializeFailed, Message: "lookup before initialize"})
				continue
			}
			id := *req.ID
			reqCtx, cancel := context.WithCancel(serveCtx)
			stateMu.Lock()
			cancels[id] = cancel
			stateMu.Unlock()
			wg.Add(1)
			go func(reqID int64, method string, params json.RawMessage) {
				defer wg.Done()
				defer cancel()
				result, err := cfg.Handler.Handle(reqCtx, method, params)
				stateMu.Lock()
				delete(cancels, reqID)
				stateMu.Unlock()
				if err != nil {
					_ = sendError(reqID, err)
					return
				}
				_ = sendResult(reqID, result)
			}(id, req.Method, req.Params)
		case "cancel":
			var p cancelParams
			if err := json.Unmarshal(req.Params, &p); err == nil {
				stateMu.Lock()
				cancel := cancels[p.ID]
				stateMu.Unlock()
				if cancel != nil {
					cancel()
				}
			}
		case "shutdown":
			cancelAll()
			if req.ID != nil {
				_ = sendResult(*req.ID, map[string]any{})
			}
			done := make(chan struct{})
			go func() {
				wg.Wait()
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(time.Second):
			}
			return nil
		}
	}
}
