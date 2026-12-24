package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func connectClient(t *testing.T, opts options) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	serverSide, clientSide := mcp.NewInMemoryTransports()
	server, err := newServer(opts).Connect(ctx, serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

func TestClientBoundary(t *testing.T) {
	t.Setenv("VNOTE_API_TOKEN", "")
	ctx := t.Context()
	session := connectClient(t, options{cli: "unused", backend: "auto"})
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"list_notebooks": true, "list_nodes": true, "get_note": true, "read_note": true, "search_notes": true, "get_operation": true}
	for _, tool := range tools.Tools {
		if !want[tool.Name] || tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Fatalf("unexpected or unsafe default tool %s", tool.Name)
		}
		if tool.Name == "list_notebooks" {
			output, _ := tool.OutputSchema.(map[string]any)
			properties, _ := output["properties"].(map[string]any)
			if output["type"] != "object" || properties["backend"] == nil || properties["items"] == nil {
				t.Fatalf("missing notebook output schema: %v", output)
			}
		}
		delete(want, tool.Name)
	}
	if len(want) != 0 {
		t.Fatalf("missing read tools: %v", want)
	}
	call := &mcp.CallToolParams{Name: "list_notebooks"}
	result, err := session.CallTool(ctx, call)
	if err != nil || !result.IsError || !strings.Contains(result.Content[0].(*mcp.TextContent).Text, "invalid_token") {
		t.Fatalf("missing credentials should be a tool error: %v, %v", result, err)
	}
	call.Arguments = map[string]string{"auth": "owner", "cli": "other"}
	result, err = session.CallTool(ctx, call)
	if err != nil || !result.IsError || len(result.Content) != 1 {
		t.Fatalf("expected tool input rejection: %v, %v", result, err)
	}
	message, ok := result.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(message.Text, "invalid_arguments") {
		t.Fatalf("expected schema rejection before credential lookup: %v", result.Content)
	}
}

func TestQueuedCallGetsFullProcessBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := cliClient{slot: make(chan struct{}, 1)}
		client.slot <- struct{}{}
		go func() {
			time.Sleep(29 * time.Second)
			<-client.slot
		}()
		ctx, release := client.acquire(t.Context())
		if release == nil {
			t.Fatal("queued request was not admitted")
		}
		defer release()
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) <= 30*time.Second {
			t.Fatal("queue wait consumed the CLI operation deadline")
		}
		short, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, got := client.acquire(short); got != nil {
			got()
			t.Fatal("admitted a cancelled request")
		}
	})
}

func decodeListing(data []byte) (listing, error) {
	result := decodeReply(data, 0, 1, "auto", request{method: "notebook.list"})
	if result == nil || result.IsError {
		return listing{}, errInvalidReply
	}
	var got listing
	err := json.Unmarshal(result.StructuredContent.(json.RawMessage), &got)
	return got, err
}

func TestListing(t *testing.T) {
	raw := decodeReply([]byte(`{"version":1,"id":1,"ok":true,"backend":"http","data":{"items":[{"id":"nb-a","name":"笔记","description":"Work notes","readOnly":false,"capabilities":{"read":true,"write":true,"trash":false}},{"id":"nb-b","name":"Personal","readOnly":true,"capabilities":{"read":true,"write":false,"trash":false}}]}}`), 0, 1, "auto", request{method: "notebook.list"})
	if raw == nil || raw.IsError {
		t.Fatalf("unexpected discovery failure: %v", raw)
	}
	payload := raw.StructuredContent.(json.RawMessage)
	var parsed struct {
		Backend string           `json:"backend"`
		Items   []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil || parsed.Backend != "http" || len(parsed.Items) != 2 {
		t.Fatalf("unexpected serialized listing: %s, %v", payload, err)
	}
	if parsed.Items[0]["description"] != "Work notes" {
		t.Fatalf("expected notebook description to be preserved: %v", parsed.Items[0])
	}
	if _, exists := parsed.Items[1]["description"]; exists {
		t.Fatalf("expected absent notebook description to be omitted: %v", parsed.Items[1])
	}
	var got listing
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatal(err)
	}
	book := got.Items[0]
	if book.ID != "nb-a" || book.Name != "笔记" || book.Description != "Work notes" || book.ReadOnly || !book.Capabilities.Write {
		t.Fatalf("lost notebook properties: %+v", book)
	}
}

func TestEmptyListingAndInvalidResponses(t *testing.T) {
	const empty = `{"version":1,"id":1,"ok":true,"backend":"local","data":{"items":[]}}`
	got, err := decodeListing([]byte(empty))
	if err != nil || got.Backend != "local" || got.Items == nil || len(got.Items) != 0 {
		t.Fatalf("empty grant should succeed: %+v, %v", got, err)
	}
	for _, test := range []struct{ old, replacement string }{
		{`"version":1`, `"version":2`},
		{`"id":1`, `"id":2`},
		{`true`, `false`},
		{`"local"`, `"ipc"`},
		{`[]`, `null`},
		{`[]`, `[{}]`},
		{`[]`, `"sensitive input"`},
		{`}}`, `}} {}`},
	} {
		raw := strings.Replace(empty, test.old, test.replacement, 1)
		if _, err := decodeListing([]byte(raw)); !errors.Is(err, errInvalidReply) {
			t.Errorf("invalid %s returned %v", test.old, err)
		}
	}
}

func TestReplySizeBoundary(t *testing.T) {
	var output replyBuffer
	if _, err := output.Write(make([]byte, maxMessage)); err != nil {
		t.Fatal(err)
	}
	if _, err := output.Write([]byte{'x'}); !errors.Is(err, errInvalidReply) {
		t.Fatalf("accepted an oversized response: %v", err)
	}
}
