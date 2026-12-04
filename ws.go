package executor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/coder/websocket"
)

type Options struct {
	BasePath            string
	WSURL               string
	Headers             http.Header
	OnKMLResults        func(results []ExecutionResult, filesEdited []FileEditStat)
	OnWSError           func(err error)
	OnPermissionRequest PermissionHandler
	OnCommandOutput     CommandOutputHandler
}

type DiffLine struct {
	Type    string `json:"type"`
	OldLine int    `json:"oldLine,omitempty"`
	NewLine int    `json:"newLine,omitempty"`
	Text    string `json:"text"`
}

type FileEditStat struct {
	FileName string     `json:"fileName"`
	DirPath  string     `json:"dirPath"`
	FullPath string     `json:"fullPath"`
	Ext      string     `json:"ext"`
	Added    int        `json:"added"`
	Removed  int        `json:"removed"`
	Diff     []DiffLine `json:"diff,omitempty"`
}

// NewKyronixExecutorWithOptions creates an executor and, if WSURL is set,
// automatically connects to the Kyronix WebSocket relay/server to listen for kml_request frames.
func NewKyronixExecutorWithOptions(ctx context.Context, opts Options) (*KyronixExecutor, error) {
	exec := NewKyronixExecuter(opts.BasePath)
	if opts.OnPermissionRequest != nil {
		exec.OnPermissionRequest(opts.OnPermissionRequest)
	}
	if opts.OnCommandOutput != nil {
		exec.OnCommandOutput(opts.OnCommandOutput)
	}
	if opts.WSURL != "" {
		if err := exec.ConnectWebSocket(ctx, opts.WSURL, opts.Headers, opts.OnKMLResults, opts.OnWSError); err != nil {
			return nil, err
		}
	}
	return exec, nil
}

// ConnectWebSocket dials the given WebSocket URL and listens for remote kml_request messages.
func (e *KyronixExecuter) ConnectWebSocket(
	ctx context.Context,
	wsURL string,
	headers http.Header,
	onResults func(results []ExecutionResult, filesEdited []FileEditStat),
	onErr func(err error),
) error {
	var dialOpts *websocket.DialOptions
	if headers != nil {
		dialOpts = &websocket.DialOptions{HTTPHeader: headers}
	}

	conn, _, err := websocket.Dial(ctx, wsURL, dialOpts)
	if err != nil {
		return fmt.Errorf("executor: failed to connect to WebSocket %s: %w", wsURL, err)
	}
	conn.SetReadLimit(16 * 1024 * 1024)

	var writeMu sync.Mutex

	go func() {
		defer conn.Close(websocket.StatusNormalClosure, "closed")
		for {
			_, raw, readErr := conn.Read(ctx)
			if readErr != nil {
				if onErr != nil && ctx.Err() == nil {
					onErr(readErr)
				}
				return
			}

			var msg struct {
				Type        string `json:"type"`
				ExecutionID string `json:"executionId"`
				KMLResponse string `json:"kmlResponse"`
			}
			if json.Unmarshal(raw, &msg) != nil {
				continue
			}

			if msg.Type == "kml_request" {
				calls, _ := ParseKML(msg.KMLResponse)
				before := snapshotFilesForCalls(e.basePath, calls)

				results, execErr := e.Execute(ctx, msg.KMLResponse)
				var filesEdited []FileEditStat
				if execErr == nil {
					filesEdited = buildFileEditStats(e.basePath, results, before)
				}

				respPayload := map[string]any{
					"type":        "kml_result",
					"executionId": msg.ExecutionID,
					"results":     results,
					"filesEdited": filesEdited,
				}
				if execErr != nil {
					respPayload["error"] = execErr.Error()
				}

				if onResults != nil {
					onResults(results, filesEdited)
				}

				respBytes, _ := json.Marshal(respPayload)
				writeMu.Lock()
				_ = conn.Write(ctx, websocket.MessageText, respBytes)
				writeMu.Unlock()
			}
		}
	}()

	return nil
}

func isFileEditTool(name string) bool {
	switch name {
	case "write_file", "modify_line_between", "write_in_between", "delete_line", "delete_file":
		return true
	default:
		return false
	}
}

func snapshotFilesForCalls(basePath string, calls []KMLToolCall) map[string][]string {
	snaps := make(map[string][]string)
	for _, c := range calls {
		if !isFileEditTool(c.Tool) {
			continue
		}
		p := c.Args["path"]
		if p == "" {
			continue
		}
		abs := resolvePath(basePath, p)
		if _, seen := snaps[abs]; seen {
			continue
		}
		if data, err := os.ReadFile(abs); err == nil {
			snaps[abs] = splitLinesNoTrail(string(data))
		} else {
			snaps[abs] = nil
		}
	}
	return snaps
}

func buildFileEditStats(basePath string, results []ExecutionResult, before map[string][]string) []FileEditStat {
	seen := make(map[string]bool)
	var stats []FileEditStat

	for _, res := range results {
		if !res.Success || !isFileEditTool(res.Tool) {
			continue
		}
		p := res.Args["path"]
		if p == "" {
			continue
		}
		abs := resolvePath(basePath, p)
		if seen[abs] {
			continue
		}
		seen[abs] = true

		oldLines := before[abs]
		var newLines []string
		if data, err := os.ReadFile(abs); err == nil {
			newLines = splitLinesNoTrail(string(data))
		}

		added, removed, diff := ComputeLineDiff(oldLines, newLines)
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(abs)), ".")
		if ext == "" {
			ext = "file"
		}
		stats = append(stats, FileEditStat{
			FileName: filepath.Base(abs),
			DirPath:  filepath.ToSlash(filepath.Dir(abs)),
			FullPath: filepath.ToSlash(abs),
			Ext:      ext,
			Added:    added,
			Removed:  removed,
			Diff:     diff,
		})
	}
	return stats
}

func splitLinesNoTrail(content string) []string {
	if content == "" {
		return nil
	}
	content = strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(content, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func ComputeLineDiff(oldLines, newLines []string) (added, removed int, diff []DiffLine) {
	n := len(oldLines)
	m := len(newLines)
	if n == 0 && m == 0 {
		return 0, 0, nil
	}
	if n == 0 {
		diff = make([]DiffLine, m)
		for j, line := range newLines {
			diff[j] = DiffLine{Type: "add", NewLine: j + 1, Text: line}
		}
		return m, 0, diff
	}
	if m == 0 {
		diff = make([]DiffLine, n)
		for i, line := range oldLines {
			diff[i] = DiffLine{Type: "del", OldLine: i + 1, Text: line}
		}
		return 0, n, diff
	}

	// Guard against huge DP tables
	if n*m > 200000 {
		diff = make([]DiffLine, 0, n+m)
		for i, line := range oldLines {
			diff = append(diff, DiffLine{Type: "del", OldLine: i + 1, Text: line})
		}
		for j, line := range newLines {
			diff = append(diff, DiffLine{Type: "add", NewLine: j + 1, Text: line})
		}
		return m, n, diff
	}

	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	var raw []DiffLine
	i, j := 0, 0
	for i < n && j < m {
		if oldLines[i] == newLines[j] {
			raw = append(raw, DiffLine{Type: "context", OldLine: i + 1, NewLine: j + 1, Text: oldLines[i]})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			raw = append(raw, DiffLine{Type: "del", OldLine: i + 1, Text: oldLines[i]})
			removed++
			i++
		} else {
			raw = append(raw, DiffLine{Type: "add", NewLine: j + 1, Text: newLines[j]})
			added++
			j++
		}
	}
	for i < n {
		raw = append(raw, DiffLine{Type: "del", OldLine: i + 1, Text: oldLines[i]})
		removed++
		i++
	}
	for j < m {
		raw = append(raw, DiffLine{Type: "add", NewLine: j + 1, Text: newLines[j]})
		added++
		j++
	}
	return added, removed, raw
}
