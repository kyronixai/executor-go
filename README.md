# Kyronix Executor SDK for Go (`executor-go`)

Official client-side and worker tool execution engine for the **Kyronix AI Platform**. Parses Kyronix XML/KML tool markup emitted by LLMs and safely executes operations (Filesystem, Terminal, Git, HTTP) inside the user's workspace.

---

## Features

- **Kyronix KML Parser**: Fast streaming token-based parser extracting `<tool name="...">...</tool>` tags and nested parameters.
- **Built-in Toolsets**:
  - **Filesystem**: `read_file`, `write_file`, `delete_file`, `move_file`, `copy_file`, `list_dir`, `create_dir`, `read_lines`, `modify_line_between`, `delete_line`, `write_in_between`.
  - **Terminal**: Sandboxed shell execution with stdout/stderr capture and exit code detection.
  - **Git**: `git_clone`, `git_commit`, `git_branch`.
  - **HTTP**: `http_request` (GET, POST, PUT, DELETE, PATCH).
- **Custom Tool Registration**: Register custom tool handlers with thread-safe dispatch.
- **Lifecycle Teardown Hooks**: `OnClose(func(sessionID string))` and `Close(sessionID)`.

---

## Installation

```bash
go get github.com/kyronixai/executor-go
```

---

## Quickstart

```go
package main

import (
    "context"
    "fmt"
    "log"

    "github.com/kyronixai/executor-go"
)

func main() {
    // 1. Initialize executor with target workspace root
    exec := executor.NewKyronixExecutor("./workspace")

    // 2. Register close notification handler
    exec.OnClose(func(sessionID string) {
        fmt.Printf("Session closed: %s\n", sessionID)
    })

    // 3. Execute tools from LLM response
    response := `I'll create the file now.
<tool name="write_file">
  <path>config.json</path>
  <content>{"env": "production"}</content>
</tool>`

    results, err := exec.ExecuteKML(context.Background(), response)
    if err != nil {
        log.Fatalf("Execution error: %v", err)
    }

    for _, res := range results {
        fmt.Printf("Tool: %s | Success: %t | Output: %s\n", res.Tool, res.Success, res.Output)
    }

    // 4. Register a custom tool
    exec.Register("custom_ping", func(ctx context.Context, args map[string]string) (string, error) {
        target := args["target"]
        return fmt.Sprintf("pong: %s", target), nil
    })
}
```

---

## Supported Tools

| Tool Name | Parameters | Description |
| :--- | :--- | :--- |
| `read_file` | `path` | Reads complete contents of a file. |
| `write_file` | `path`, `content` | Writes or overwrites a file. |
| `delete_file` | `path` | Deletes a file. |
| `move_file` | `source`, `destination` | Moves/renames a file. |
| `copy_file` | `source`, `destination` | Copies a file. |
| `list_dir` | `path` | Lists directory entries. |
| `create_dir` | `path` | Creates directory recursively. |
| `read_lines` | `path`, `start_line`, `end_line` | Reads specified line range. |
| `modify_line_between` | `path`, `start_line`, `end_line`, `content` | Replaces line range. |
| `delete_line` | `path`, `line_number` | Removes a specific line. |
| `write_in_between` | `path`, `line_number`, `content` | Inserts content at line. |
| `terminal` | `command` | Executes shell command. |
| `git_clone` | `url`, `directory` | Clones a git repository. |
| `git_commit` | `message` | Stages all and creates commit. |
| `git_branch` | `name` | Creates or checks out branch. |
| `http_request` | `url`, `method`, `body`, `headers` | Performs an HTTP call. |

---

## License

MIT
