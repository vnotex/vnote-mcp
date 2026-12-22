package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestClientBoundary(t *testing.T) {
	t.Setenv("VNOTE_API_TOKEN", "")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	server, err := newServer("unused").Connect(ctx, serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "list_notebooks" ||
		tools.Tools[0].Annotations == nil || !tools.Tools[0].Annotations.ReadOnlyHint {
		t.Fatalf("expected only read-only notebook discovery: %v, %v", tools, err)
	}
	call := &mcp.CallToolParams{Name: "list_notebooks"}
	result, err := session.CallTool(ctx, call)
	if err != nil || !result.IsError || result.StructuredContent != nil {
		t.Fatalf("missing credentials should be a tool error: %v, %v", result, err)
	}
	call.Arguments = map[string]string{"auth": "owner", "cli": "other"}
	result, err = session.CallTool(ctx, call)
	if err != nil || !result.IsError || len(result.Content) != 1 {
		t.Fatalf("expected tool input rejection: %v, %v", result, err)
	}
	message, ok := result.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(message.Text, "additional properties") {
		t.Fatalf("expected schema rejection before credential lookup: %v", result.Content)
	}
}

func TestListing(t *testing.T) {
	got, err := decodeListing([]byte(`{"version":1,"id":1,"ok":true,"backend":"http","data":{"items":[{"id":"nb-a","name":"笔记","readOnly":false,"capabilities":{"read":true,"write":true,"trash":false}}]}}`))
	if err != nil || got.Backend != "http" || len(got.Items) != 1 {
		t.Fatalf("unexpected discovery result: %+v, %v", got, err)
	}
	book := got.Items[0]
	if book.ID != "nb-a" || book.Name != "笔记" || book.ReadOnly || !book.Capabilities.Write {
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
	if _, err := output.Write(make([]byte, maxReply)); err != nil {
		t.Fatal(err)
	}
	if _, err := output.Write([]byte{'x'}); !errors.Is(err, errInvalidReply) {
		t.Fatalf("accepted an oversized response: %v", err)
	}
}
