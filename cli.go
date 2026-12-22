package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxMessage = 1 << 20

type cliClient struct {
	options
	slot     chan struct{}
	sequence atomic.Uint64
}

type request struct {
	method string
	raw    json.RawMessage
	params map[string]any
	write  bool
}

var errInvalidReply = errors.New("invalid VNote CLI RPC response")

type replyBuffer struct {
	data     bytes.Buffer
	overflow bool
}

func (b *replyBuffer) Write(p []byte) (int, error) {
	if len(p) > maxMessage-b.data.Len() {
		b.overflow = true
		return 0, errInvalidReply
	}
	return b.data.Write(p)
}

func (c *cliClient) acquire(ctx context.Context) (context.Context, func()) {
	// Time waiting for another CLI must not consume the subprocess budget.
	queue, stop := context.WithTimeout(ctx, 35*time.Second)
	defer stop()
	select {
	case c.slot <- struct{}{}:
		if queue.Err() != nil {
			<-c.slot
			return nil, nil
		}
	case <-queue.Done():
		return nil, nil
	}
	// Allow the CLI's own 30-second deadline to report known operation facts.
	process, cancel := context.WithTimeout(ctx, 35*time.Second)
	return process, func() {
		cancel()
		<-c.slot
	}
}

func (c *cliClient) call(ctx context.Context, req request) *mcp.CallToolResult {
	if os.Getenv("VNOTE_API_TOKEN") == "" {
		return failure("", "invalid_token", nil)
	}
	if _, pinned := os.LookupEnv("VNOTE_API_URL"); pinned && c.backend == "local" {
		return failure("", "invalid_configuration", nil)
	}
	ctx, release := c.acquire(ctx)
	if release == nil {
		return failure("", "deadline_exceeded", nil)
	}
	defer release()
	id := c.sequence.Add(1)
	var input bytes.Buffer
	encoder := json.NewEncoder(&input)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(struct {
		Version int             `json:"version"`
		ID      uint64          `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}{1, id, req.method, req.raw}); err != nil {
		return failure("", "invalid_arguments", nil)
	}
	if input.Len() > maxMessage {
		return failure("", "too_large", nil)
	}
	cmd := exec.CommandContext(ctx, c.cli, "rpc", "--auth", "client", "--backend", c.backend)
	cmd.WaitDelay = time.Second
	cmd.Stdin = &input
	var output replyBuffer
	cmd.Stdout = &output
	// Never pass a note, token, or user-provided option on argv. Never mirror stderr.
	if err := cmd.Start(); err != nil {
		return failure("", "cli_unavailable", nil)
	}
	err := cmd.Wait()
	var exit *exec.ExitError
	if !output.overflow && (err == nil || errors.As(err, &exit)) {
		if result := decodeReply(output.data.Bytes(), cmd.ProcessState.ExitCode(), id, c.backend, req); result != nil {
			return result
		}
	}
	// A lost response is not a rejection. In particular, do not switch backend
	// or submit a mutation a second time after timeout, cancellation or bad JSON.
	if req.write {
		return failure("", "outcome_unknown", &operation{State: "unknown"})
	}
	if ctx.Err() != nil {
		return failure("", "deadline_exceeded", nil)
	}
	return failure("", "invalid_response", nil)
}
