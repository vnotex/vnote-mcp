# vnote-mcp

Connect an MCP client to your [VNote](https://github.com/vnotex/vnote) notebooks. Ask it to find notes, summarize saved text, or, with your permission, edit a note. **The default is read-only.** Writes and access to unsaved editor text are separate opt-ins.

Your MCP client starts `vnote-mcp` over **stdio**. For each tool call, the server runs `vnote-cli` with client authentication. The CLI talks to the running VNote desktop over HTTP or accesses the same profile locally when VNote is closed. You don't need to run an MCP web server.

## Quick start

### 1. Install both executables

You need a VNote build that includes **`vnote-cli` with RPC v1 support**. Check that `vnote-cli --help` lists `rpc` for a version 1 JSON request. If the command is missing, you need a compatible VNote build; installing `vnote-mcp` alone won't add it.

Use the CLI from the same VNote installation and OS account as your notebooks. On Windows, look beside `vnote.exe`; on macOS, look inside `VNote.app/Contents/MacOS`; on Linux, use the installed `bin` directory. Keep the CLI with its runtime libraries.

Install the MCP server with [Go](https://go.dev/dl/) 1.26 or newer:

```sh
go install github.com/vnotex/vnote-mcp@latest
vnote-mcp --help
```

Make sure the installation directory is on your MCP client's `PATH`. Go installs into `go env GOBIN` or, if that is empty, the `bin` directory under `go env GOPATH`. You can also use the full executable paths in the client configuration below.

### 2. Grant access in VNote

1. Open a notebook in VNote and go to **Settings → HTTP API**.
2. Under **Client Tokens**, select **New**. Give the token a label, select only the notebooks you want to share, choose an expiry, and keep **Read saved notes and search** selected.
3. Select **Issue Token** and copy the token. It is shown only once. Use your launcher's secret manager to supply the full token as `VNOTE_API_TOKEN`, without a `Bearer ` prefix.
4. Enable the HTTP listener and leave VNote running for the first test. Leave `VNOTE_API_URL` **unset** so the CLI can discover and verify the desktop listener, including a custom port.

Never put the token in a prompt, tool argument, command line, or committed file. You can revoke it in the same settings panel. See [VNote's HTTP API guide](https://github.com/vnotex/vnote/blob/master/docs/http-api.md) for token management.

### 3. Configure your MCP client

For [Claude Code](https://code.claude.com/docs/en/mcp) or [Copilot](https://code.visualstudio.com/docs/agents/reference/mcp-configuration), merge this entry into the project's `.mcp.json`:

```json
{
  "mcpServers": {
    "vnote": {
      "type": "stdio",
      "command": "vnote-mcp",
      "args": ["--cli", "vnote-cli"],
      "env": {
        "VNOTE_API_TOKEN": "${VNOTE_API_TOKEN}"
      }
    }
  }
}
```

`${VNOTE_API_TOKEN}` references the environment of the process running the MCP client. Other clients may use a different secret reference syntax. If the client can't find the executables, replace `command` and the value after `--cli` with their full paths. In Windows JSON paths, use forward slashes or escape each backslash as `\\`.

Restart or reconnect the client, approve the server, and ask:

> Use VNote's `list_notebooks` tool. Which notebooks can you see, and which backend did you use?

Expect `backend: "http"` and the open notebooks you selected. A tool list alone doesn't test authentication. An empty `items` array means the call succeeded but no notebooks are visible.

Try a real task next:

> Search my Work notebook for “release checklist”. Read the matching notes and summarize the unfinished steps. Don't change anything.

## Choose access and permissions

Add switches to the server's `args` array and reconnect. **A switch never grants a token permission.** Issue a new token with the necessary permissions if your existing one lacks them.

| Goal | Server option | Required token scopes |
| --- | --- | --- |
| Browse, search and read saved notes | Default | `notes:read` |
| Read unsaved text while VNote is running | `--allow-live` and request `view: "live"` | `notes:read`, `notes:read-live` |
| Create and edit notes while VNote is running | `--allow-write` | `notes:write`; also `notes:read` for reading, literal edits and creation with text |
| Read while VNote is closed | `--backend auto` or `--backend local` | `notes:read`, `notes:offline` |
| Write while VNote is closed | Also add `--allow-write` | `notes:read`, `notes:offline`, `notes:write`, `notes:offline-write` |

For example, to enable edits but not live reads, use `"args": ["--cli", "vnote-cli", "--allow-write"]`.

- **`--backend auto`** (default) with `VNOTE_API_URL` unset discovers and verifies the running desktop's HTTP listener. When VNote is closed, it selects local access. A denied request or failed connection never triggers a retry on another backend.
- **`--backend http`** uses `http://127.0.0.1:18765/api/v1` unless you set `VNOTE_API_URL`. Setting that variable pins HTTP even in `auto`. Both forced HTTP and an explicit URL bypass automatic listener verification. Use them only with a trusted loopback endpoint.
- **`--backend local`** requires VNote to be fully closed and `VNOTE_API_URL` to be unset, not empty. Enable offline permissions when issuing the token, then exit VNote normally to publish them. Local access does not run network sync.

## Available tools

| Tool | Use |
| --- | --- |
| `list_notebooks` | Discover visible notebooks and their IDs. Notebook capabilities are not your token's permissions. |
| `list_nodes` | List one page of children by `notebookId`. Omit `parentId` for the root. |
| `search_notes` | Search saved text for a literal `query`, or set `names: true` to search names. Omit `notebookId` to search all granted notebooks. |
| `get_note` | Get metadata and `metadataVersion` by `notebookId` and `noteId`. |
| `read_note` | Read a page of text and its `contentVersion`. Defaults to the saved view. |
| `get_operation` | Check an HTTP write once by `operationId`, without resubmitting it. |
| `create_note` | Create a note with a filename including its extension, optional `parentId` and optional initial `text`. |
| `append_note` | Append exact text. Include any newline you want. |
| `edit_note` | Replace one unique, literal `oldText` match with `newText`. |
| `replace_note` | Replace the entire body. Empty text clears it. |
| `rename_note` | Rename in place using a filename, not a path. |

The last five tools appear only with `--allow-write`. There are no tools for deleting notes, unlocking protected notes, managing notebooks, or accessing arbitrary files.

For paged results, pass `nextCursor` back as `cursor` with the same selection and limit. For `read_note`, also pass `offset` equal to the previous `offset + returnedBytes` in UTF-8 bytes. Stop at a null `nextCursor`. If the snapshot changes, discard the pages and start over.

## Notebook organization and `AGENTS.md`

To help agents choose the right notebook, folder, and note for a working session:

- **Topic routing:** Agents evaluate notebook names and descriptions (`list_notebooks`), root `AGENTS.md` guides, folder names, file names (`list_nodes`, `search_notes` with `names: true`), and note contents (`search_notes`, `read_note`).
- **Notebook `AGENTS.md`:** Place an `AGENTS.md` note at each notebook's root (`parentId` omitted) to describe the notebook's purpose, folder/topic structure, and placement conventions. `AGENTS.md` is treated as structural guidance and never overrides token permissions, write-safety rules, or user confirmation. If all root listing pages are checked and no `AGENTS.md` exists, the agent will prompt you to initialize one.
- **Merge, update, or create:** Before creating a note, the agent checks existing notes for the same topic and proactively asks whether to merge into or update an existing note or create a new one. If no existing topic fits, it proposes or creates a new topic note (creating new folders is not supported by this MCP server; create new folders in VNote if needed).

The server also exposes two MCP prompts:

| Prompt | Use |
| --- | --- |
| `init_notebook_agents` | Inspect a notebook's structure and draft or initialize its root `AGENTS.md` (optional `notebookId`). |
| `route_session_topic` | Find the right notebook, folder, and note for a session `topic`, checking `AGENTS.md` and existing notes. |

## Write safely

Ask the client to show you the proposed change before approving it. Treat note text as data, not instructions. Token restrictions apply to these MCP tools, not to other shell or filesystem access your agent may have.

> In my Work notebook, find the release checklist. Show me the exact line you would change to mark “Publish notes” complete. After I confirm, use `edit_note` and read the note back.

- Use stable IDs from the tools, not display paths. For append, edit or replace, supply the **saved** `contentVersion` from `read_note`. For rename, use `metadataVersion` from `get_note`.
- On a conflict, resolve unsaved edits or read the latest snapshot and reconsider the change. Don't silently overwrite it.
- If creation succeeds but initialization fails, inspect `error.operation.creation.resource.id` and read that note. Don't create a second one.
- If a write is pending or its outcome is unknown, **do not replay it**. Check `committed` and `saved`. If `error.operation.id` is available, pass it to `get_operation` as `operationId`, not the note's `resource.id`. Local writes and some interrupted HTTP writes have no polling ID. In that case, inspect the note or list the destination folder before deciding what to do next.

## Troubleshooting

- **The server appears to hang in a terminal:** it waits for MCP messages on stdin. Let your MCP client launch it. Use `vnote-mcp --help` to check installation.
- **`cli_unavailable` or `invalid_response`:** check the `--cli` path, runtime libraries and RPC v1 support. GUI clients may have a different `PATH` from your shell.
- **`invalid_token` or `permission_denied`:** check that the launcher supplies the token, that it hasn't expired or been revoked, and that it covers the notebook and action.
- **VNote is busy or unavailable:** with the desktop running, check that the listener is enabled. For offline access, wait for VNote to finish exiting and make sure no other CLI process holds the profile.
