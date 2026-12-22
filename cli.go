package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"
)

const maxReply = 1 << 20

// Each invocation has its own pipes and exactly one request/response pair.
const listRequest = `{"version":1,"id":1,"method":"notebook.list","params":{}}`

type notebook struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	ReadOnly     bool   `json:"readOnly"`
	Capabilities struct {
		Read  bool `json:"read"`
		Write bool `json:"write"`
		Trash bool `json:"trash"`
	} `json:"capabilities"`
}

type listing struct {
	Backend string     `json:"backend"`
	Items   []notebook `json:"items"`
}

var errInvalidReply = errors.New("invalid VNote CLI RPC response")

type replyBuffer struct{ data bytes.Buffer }

func (b *replyBuffer) Write(p []byte) (int, error) {
	if len(p) > maxReply-b.data.Len() {
		return 0, errInvalidReply
	}
	return b.data.Write(p)
}

func decodeListing(data []byte) (listing, error) {
	var reply struct {
		Version int    `json:"version"`
		ID      int    `json:"id"`
		OK      bool   `json:"ok"`
		Backend string `json:"backend"`
		Data    struct {
			Items []notebook `json:"items"`
		} `json:"data"`
	}
	if !utf8.Valid(data) || json.Unmarshal(data, &reply) != nil ||
		reply.Version != 1 || reply.ID != 1 || !reply.OK || reply.Data.Items == nil ||
		(reply.Backend != "http" && reply.Backend != "local") {
		return listing{}, errInvalidReply
	}
	for _, book := range reply.Data.Items {
		if book.ID == "" {
			return listing{}, errInvalidReply
		}
	}
	return listing{Backend: reply.Backend, Items: reply.Data.Items}, nil
}

func listNotebooks(ctx context.Context, cli string) (listing, error) {
	if os.Getenv("VNOTE_API_TOKEN") == "" {
		return listing{}, errors.New("configure VNOTE_API_TOKEN in the MCP launcher")
	}
	// Allow the CLI's default 30-second request deadline to expire first.
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli, "rpc", "--auth", "client")
	cmd.WaitDelay = time.Second
	cmd.Stdin = strings.NewReader(listRequest)
	var output replyBuffer
	cmd.Stdout = &output
	// Never forward CLI stderr, raw errors, or a failed response to the model.
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return listing{}, ctx.Err()
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return listing{}, errors.New("could not run vnote-cli; check the configured executable")
		}
		switch exit.ExitCode() {
		case 3, 4:
			return listing{}, errors.New("VNote denied access; check the client token and read grants")
		case 7, 9:
			return listing{}, errors.New("VNote is busy or unavailable")
		default:
			return listing{}, errors.New("VNote notebook discovery failed")
		}
	}
	return decodeListing(output.data.Bytes())
}
