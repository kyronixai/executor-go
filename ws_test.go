package executor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestExecutorWebSocket(t *testing.T) {
	tmpDir := t.TempDir()
	doneCh := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			t.Errorf("accept ws: %v", err)
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")

		reqBytes, _ := json.Marshal(map[string]any{
			"type":        "kml_request",
			"executionId": "exec_ws_1",
			"kmlResponse": `<tool name="write_file"><path>ws_hello.txt</path><content>hello ws</content></tool>`,
		})
		if err := conn.Write(r.Context(), websocket.MessageText, reqBytes); err != nil {
			t.Errorf("write kml_request: %v", err)
			return
		}

		_, respBytes, err := conn.Read(r.Context())
		if err != nil {
			t.Errorf("read kml_result: %v", err)
			return
		}

		var resp struct {
			Type        string            `json:"type"`
			ExecutionID string            `json:"executionId"`
			Results     []ExecutionResult `json:"results"`
			FilesEdited []FileEditStat    `json:"filesEdited"`
		}
		if err := json.Unmarshal(respBytes, &resp); err != nil {
			t.Errorf("unmarshal kml_result: %v", err)
			return
		}
		if resp.Type != "kml_result" || resp.ExecutionID != "exec_ws_1" {
			t.Errorf("unexpected response header: %+v", resp)
		}
		if len(resp.Results) != 1 || !resp.Results[0].Success {
			t.Errorf("unexpected results: %+v", resp.Results)
		}
		if len(resp.FilesEdited) != 1 || resp.FilesEdited[0].FileName != "ws_hello.txt" || resp.FilesEdited[0].Added != 1 {
			t.Errorf("unexpected filesEdited: %+v", resp.FilesEdited)
		}
		close(doneCh)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	_, err := NewKyronixExecutorWithOptions(ctx, Options{
		BasePath: tmpDir,
		WSURL:    wsURL,
	})
	if err != nil {
		t.Fatalf("NewKyronixExecutorWithOptions failed: %v", err)
	}

	select {
	case <-doneCh:
	case <-ctx.Done():
		t.Fatal("timed out waiting for WebSocket kml_result")
	}

	data, err := os.ReadFile(filepath.Join(tmpDir, "ws_hello.txt"))
	if err != nil || string(data) != "hello ws" {
		t.Fatalf("unexpected file content: %q (err=%v)", string(data), err)
	}
}
