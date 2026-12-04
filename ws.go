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
}

type FileEditStat struct {
	FileName string `json:"fileName"`
	DirPath  string `json:"dirPath"`
	FullPath string `json:"fullPath"`
	Ext      string `json:"ext"`
	Added    int    `json:"added"`
	Removed  int    `json:"removed"`
}

// NewKyronixExecutorWithOptions creates an executor and, if WSURL is set,
// automatically connects to the Kyronix WebSocket relay/server to listen for kml_request frames.
func NewKyronixExecutorWithOptions(ctx context.Context, opts Options) (*KyronixExecutor, error) {
	exec := NewKyronixExecuter(opts.BasePath)
	if opts.OnPermissionRequest != nil {
		exec.OnPermissionRequest(opts.OnPermissionRequest)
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

		added, removed := diffLinesCount(oldLines, newLines)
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

func diffLinesCount(oldLines, newLines []string) (added, removed int) {
	if len(oldLines) == 0 {
		return len(newLines), 0
	}
	if len(newLines) == 0 {
		return 0, len(oldLines)
	}
	oldCounts := make(map[string]int, len(oldLines))
	for _, l := range oldLines {
		oldCounts[l]++
	}
	matched := 0
	for _, l := range newLines {
		if oldCounts[l] > 0 {
			oldCounts[l]--
			matched++
		}
	}
	return len(newLines) - matched, len(oldLines) - matched
}
