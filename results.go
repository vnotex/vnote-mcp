package main

import (
	"encoding/json"
	"regexp"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The CLI validates notebook access, response bodies and snapshot consistency.
// Project only the public result fields, never raw process output or diagnostics.
type notebook struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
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

type node struct {
	NotebookID      string  `json:"notebookId"`
	ID              *string `json:"id"`
	Name            string  `json:"name"`
	Path            string  `json:"path"`
	Type            string  `json:"type"`
	ReadOnly        bool    `json:"readOnly"`
	ContentReadable bool    `json:"contentReadable"`
	MetadataVersion string  `json:"metadataVersion,omitempty"`
	Capabilities    struct {
		StableID     bool `json:"stableId"`
		ReadContent  bool `json:"readContent"`
		WriteContent bool `json:"writeContent"`
		Rename       bool `json:"rename"`
		Trash        bool `json:"trash"`
	} `json:"capabilities"`
}

type page struct {
	NotebookID       string  `json:"notebookId"`
	ID               string  `json:"id"`
	View             string  `json:"view"`
	Text             *string `json:"text"`
	Encoding         string  `json:"encoding"`
	LineEnding       string  `json:"lineEnding"`
	Dirty            bool    `json:"dirty"`
	ContentVersion   string  `json:"contentVersion"`
	NoteStateVersion string  `json:"noteStateVersion,omitempty"`
	Offset           int     `json:"offset"`
	ReturnedBytes    int     `json:"returnedBytes"`
	TotalBytes       int     `json:"totalBytes"`
	NextCursor       *string `json:"nextCursor"`
}

type hit struct {
	NotebookID string `json:"notebookId"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	Path       string `json:"path"`
	Snippet    string `json:"snippet"`
	View       string `json:"view"`
}

type resource struct {
	NotebookID       string `json:"notebookId,omitempty"`
	ID               string `json:"id,omitempty"`
	ContentVersion   string `json:"contentVersion,omitempty"`
	MetadataVersion  string `json:"metadataVersion,omitempty"`
	NoteStateVersion string `json:"noteStateVersion,omitempty"`
	RefreshRequired  bool   `json:"refreshRequired,omitempty"`
	RecoveryRequired bool   `json:"recoveryRequired,omitempty"`
}

type operation struct {
	ID        string     `json:"id,omitempty"`
	State     string     `json:"state,omitempty"`
	Committed *bool      `json:"committed"`
	Saved     *bool      `json:"saved"`
	Resource  *resource  `json:"resource,omitempty"`
	Creation  *operation `json:"creation,omitempty"`
}

type problem struct {
	Code      string     `json:"code"`
	Message   string     `json:"message"`
	Operation *operation `json:"operation,omitempty"`
}

var (
	validResource  = regexp.MustCompile(resourceID)
	validOperation = regexp.MustCompile(operationID)
	validCode      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
)

func toolResult(value any, failed bool) *mcp.CallToolResult {
	// Only structs of JSON primitives built here reach this boundary.
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return &mcp.CallToolResult{IsError: failed, StructuredContent: json.RawMessage(data),
		Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}}
}

func failure(backend, code string, op *operation) *mcp.CallToolResult {
	message := "VNote could not complete the request."
	switch code {
	case "invalid_arguments", "invalid_request":
		message = "Check the tool arguments, IDs and versions."
	case "invalid_token", "permission_denied", "insufficient_scope", "offline_denied", "offline_write_denied":
		message = "Check VNOTE_API_TOKEN and the client's notebook and action grants."
	case "invalid_configuration":
		message = "Unset VNOTE_API_URL before selecting the local backend."
	case "cli_unavailable":
		message = "Check the configured vnote-cli executable and RPC support."
	case "precondition_failed", "conflict", "unsaved_changes":
		message = "Resolve unsaved changes or read the current snapshot before reconsidering the change."
	case "ambiguous_match", "match_missing":
		message = "Read the saved text and choose exactly one literal match."
	case "too_large":
		message = "Reduce the input or page size."
	case "operation_pending":
		message = "Check the operation ID with get_operation. Do not resubmit the write."
	case "outcome_unknown", "operation_gone", "poll_interrupted", "incomplete_write":
		message = "Check the operation if available and reconcile the resource. Do not replay the write."
	}
	if op != nil && op.Creation != nil {
		message = "The note was created. Inspect creation.resource and verify its contents. Do not create it again."
	} else if op != nil && (op.Committed == nil || *op.Committed || op.Saved == nil || *op.Saved || (op.Resource != nil && op.Resource.RecoveryRequired)) && code != "operation_pending" {
		message = "The write may have taken effect. Check the operation and resource. Do not replay it."
	}
	return toolResult(struct {
		Backend string  `json:"backend,omitempty"`
		Error   problem `json:"error"`
	}{backend, problem{code, message, op}}, true)
}

func (op *operation) valid(req request, backend string, success bool) bool {
	if op == nil || (op.ID != "" && (!validOperation.MatchString(op.ID) || backend != "http")) {
		return false
	}
	if req.method == "operation.get" && op.ID != req.params["operationId"] {
		return false
	}
	if op.Creation != nil {
		if req.method != "note.create" || op.Creation.Creation != nil || !op.Creation.valid(req, backend, true) {
			return false
		}
		if op.State == "" {
			// Initialization may fail before there is a second operation.
			return !success && op.ID == "" && op.Resource == nil
		}
	}
	r := op.Resource
	if r != nil {
		if r.NotebookID != "" && (!validResource.MatchString(r.NotebookID) || (req.write && r.NotebookID != req.params["notebookId"])) {
			return false
		}
		if r.ID != "" && (!validResource.MatchString(r.ID) || (req.write && req.method != "note.create" && r.ID != req.params["noteId"]) || (op.Creation != nil && r.ID != op.Creation.Resource.ID)) {
			return false
		}
	}
	switch op.State {
	case "pending", "running":
		return !success && op.ID != "" && op.Committed == nil && op.Saved == nil
	case "unknown":
		return !success && op.Committed == nil && op.Saved == nil
	case "succeeded", "failed", "cancelled":
		if op.Committed == nil || op.Saved == nil || (backend == "http" && op.ID == "") {
			return false
		}
		return !success || (op.State == "succeeded" && *op.Committed && *op.Saved && r != nil && r.NotebookID != "" && r.ID != "" && !r.RecoveryRequired)
	}
	return false
}

// A nil result means the subprocess outcome cannot be trusted. For a write
// this is different from receiving a definite, uncommitted rejection.
func decodeReply(data []byte, exit int, id uint64, backend string, req request) *mcp.CallToolResult {
	var reply struct {
		Version int             `json:"version"`
		ID      uint64          `json:"id"`
		OK      *bool           `json:"ok"`
		Backend string          `json:"backend"`
		Data    json.RawMessage `json:"data"`
		Error   *problem        `json:"error"`
	}
	if !utf8.Valid(data) || json.Unmarshal(data, &reply) != nil || reply.Version != 1 || reply.ID != id || reply.OK == nil || *reply.OK != (exit == 0) {
		return nil
	}
	actual := reply.Backend
	selected := actual == "local" || actual == "http"
	if selected && backend != "auto" && actual != backend {
		return nil
	}
	if !*reply.OK {
		e := reply.Error
		if exit < 1 || exit > 10 || e == nil || !validCode.MatchString(e.Code) || reply.Data != nil || (!selected && actual != "" && actual != "auto") {
			return nil
		}
		if e.Operation != nil && (!selected || (!req.write && req.method != "operation.get") || !e.Operation.valid(req, actual, false)) {
			return nil
		}
		if exit == 10 && e.Operation == nil {
			return nil
		}
		return failure(actual, e.Code, e.Operation)
	}
	if !selected || reply.Error != nil || len(reply.Data) == 0 {
		return nil
	}
	if req.write || req.method == "operation.get" {
		var op operation
		if json.Unmarshal(reply.Data, &op) != nil || !op.valid(req, actual, true) {
			return nil
		}
		return toolResult(struct {
			Backend string `json:"backend"`
			operation
		}{actual, op}, false)
	}
	return readResult(actual, reply.Data, req)
}

func readResult(backend string, data []byte, req request) *mcp.CallToolResult {
	book, _ := req.params["notebookId"].(string)
	switch req.method {
	case "notebook.list":
		var out listing
		if json.Unmarshal(data, &out) != nil || out.Items == nil {
			return nil
		}
		for _, b := range out.Items {
			if !validResource.MatchString(b.ID) {
				return nil
			}
		}
		out.Backend = backend
		return toolResult(out, false)
	case "folder.list":
		var out struct {
			Backend    string  `json:"backend"`
			Items      []node  `json:"items"`
			NextCursor *string `json:"nextCursor"`
		}
		if json.Unmarshal(data, &out) != nil || out.Items == nil {
			return nil
		}
		for _, item := range out.Items {
			if item.NotebookID != book || (item.ID != nil && !validResource.MatchString(*item.ID)) {
				return nil
			}
		}
		out.Backend = backend
		return toolResult(out, false)
	case "note.search":
		var out struct {
			Backend   string `json:"backend"`
			Items     []hit  `json:"items"`
			Truncated bool   `json:"truncated"`
		}
		if json.Unmarshal(data, &out) != nil || out.Items == nil {
			return nil
		}
		for _, item := range out.Items {
			if item.View != "saved" || !validResource.MatchString(item.ID) || !validResource.MatchString(item.NotebookID) || (book != "" && item.NotebookID != book) {
				return nil
			}
		}
		out.Backend = backend
		return toolResult(out, false)
	case "note.info":
		var out struct {
			Backend string `json:"backend"`
			node
		}
		if json.Unmarshal(data, &out) != nil || out.NotebookID != book || out.ID == nil || *out.ID != req.params["noteId"] || out.MetadataVersion == "" {
			return nil
		}
		out.Backend = backend
		return toolResult(out, false)
	case "note.read":
		var out struct {
			Backend string `json:"backend"`
			page
		}
		offset, _ := req.params["offset"].(float64)
		if json.Unmarshal(data, &out) != nil || out.NotebookID != book || out.ID != req.params["noteId"] || out.Text == nil || out.ContentVersion == "" ||
			(out.View != "saved" && !(out.View == "live" && req.params["view"] == "live" && backend == "http")) ||
			out.Offset != int(offset) || out.ReturnedBytes != len(*out.Text) || out.TotalBytes < out.Offset+out.ReturnedBytes ||
			(out.NextCursor == nil) != (out.TotalBytes == out.Offset+out.ReturnedBytes) {
			return nil
		}
		out.Backend = backend
		return toolResult(out, false)
	}
	return nil
}
