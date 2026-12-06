package executor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseKML(t *testing.T) {
	kml := `
<summary>Here is the execution plan</summary>
<tool name="write_file">
  <path>src/index.ts</path>
  <content>console.log("hello");</content>
</tool>
<tool name="terminal">
  <command>echo "test command"</command>
</tool>
`
	calls, err := ParseKML(kml)
	if err != nil {
		t.Fatalf("ParseKML failed: %v", err)
	}

	if len(calls) != 2 {
		t.Fatalf("expected 2 tool calls, got %d", len(calls))
	}

	if calls[0].Tool != "write_file" || calls[0].Args["path"] != "src/index.ts" {
		t.Errorf("unexpected call 0: %+v", calls[0])
	}

	if calls[1].Tool != "terminal" || calls[1].Args["command"] != "echo \"test command\"" {
		t.Errorf("unexpected call 1: %+v", calls[1])
	}

	kmlWithAmp := `<tool name="terminal"><command>npx create-vite@latest todolist -- --template react && cd todolist && npm install &amp; echo done</command></tool>`
	ampCalls, err := ParseKML(kmlWithAmp)
	if err != nil {
		t.Fatalf("ParseKML with unescaped && failed: %v", err)
	}
	if len(ampCalls) != 1 || ampCalls[0].Args["command"] != "npx create-vite@latest todolist -- --template react && cd todolist && npm install & echo done" {
		t.Fatalf("unexpected ampCalls: %+v", ampCalls)
	}
}

func TestFilesystemTools(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "kyronix_exec_test_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	exec := NewKyronixExecuter(tmpDir)
	exec.OnPermissionRequest(func(ctx context.Context, req PermissionRequest) (PermissionDecision, error) {
		return PermissionAllowOnce, nil
	})
	ctx := context.Background()

	// 1. write_file
	kmlWrite := `
<tool name="write_file">
  <path>test.txt</path>
  <content>Line 1
Line 2
Line 3</content>
</tool>
`
	res, err := exec.Execute(ctx, kmlWrite)
	if err != nil || len(res) != 1 || !res[0].Success {
		t.Fatalf("write_file failed: %v, res: %+v", err, res)
	}

	// 2. read_file
	kmlRead := `<tool name="read_file"><path>test.txt</path></tool>`
	res, err = exec.Execute(ctx, kmlRead)
	if err != nil || len(res) != 1 || !res[0].Success {
		t.Fatalf("read_file failed: %v", err)
	}
	if !strings.Contains(res[0].Output, "Line 2") {
		t.Errorf("read_file missing Line 2: %s", res[0].Output)
	}

	// 3. read_lines
	kmlReadLines := `
<tool name="read_lines">
  <path>test.txt</path>
  <from>2</from>
  <to>3</to>
</tool>
`
	res, err = exec.Execute(ctx, kmlReadLines)
	if err != nil || len(res) != 1 || !res[0].Success {
		t.Fatalf("read_lines failed: %v", err)
	}
	expectedLines := "Line 2\nLine 3"
	if strings.TrimSpace(res[0].Output) != expectedLines {
		t.Errorf("read_lines expected '%s', got '%s'", expectedLines, res[0].Output)
	}

	// 4. modify_line_between
	kmlModify := `
<tool name="modify_line_between">
  <path>test.txt</path>
  <modifiedLineNum>2</modifiedLineNum>
  <content>Line 2 Modified</content>
</tool>
`
	res, err = exec.Execute(ctx, kmlModify)
	if err != nil || len(res) != 1 || !res[0].Success {
		t.Fatalf("modify_line_between failed: %v", err)
	}

	// Verify modification
	data, _ := os.ReadFile(filepath.Join(tmpDir, "test.txt"))
	if !strings.Contains(string(data), "Line 2 Modified") {
		t.Errorf("modify_line_between did not update line: %s", string(data))
	}

	// 5. write_in_between
	kmlInsert := `
<tool name="write_in_between">
  <path>test.txt</path>
  <linebefore>2</linebefore>
  <content>Inserted Line</content>
</tool>
`
	res, err = exec.Execute(ctx, kmlInsert)
	if err != nil || len(res) != 1 || !res[0].Success {
		t.Fatalf("write_in_between failed: %v", err)
	}

	data, _ = os.ReadFile(filepath.Join(tmpDir, "test.txt"))
	if !strings.Contains(string(data), "Inserted Line") {
		t.Errorf("write_in_between did not insert line: %s", string(data))
	}

	// 6. delete_line
	kmlDeleteLine := `
<tool name="delete_line">
  <path>test.txt</path>
  <deleteLineNum>3</deleteLineNum>
</tool>
`
	res, err = exec.Execute(ctx, kmlDeleteLine)
	if err != nil || len(res) != 1 || !res[0].Success {
		t.Fatalf("delete_line failed: %v", err)
	}

	// 7. list_dir
	kmlList := `<tool name="list_dir"><path>.</path></tool>`
	res, err = exec.Execute(ctx, kmlList)
	if err != nil || len(res) != 1 || !res[0].Success {
		t.Fatalf("list_dir failed: %v", err)
	}
	if !strings.Contains(res[0].Output, "test.txt") {
		t.Errorf("list_dir missing test.txt: %s", res[0].Output)
	}

	// 8. delete_file
	kmlDelete := `<tool name="delete_file"><path>test.txt</path></tool>`
	res, err = exec.Execute(ctx, kmlDelete)
	if err != nil || len(res) != 1 || !res[0].Success {
		t.Fatalf("delete_file failed: %v", err)
	}
}

func TestTerminalAndCloseHook(t *testing.T) {
	exec := NewKyronixExecuter()
	exec.OnPermissionRequest(func(ctx context.Context, req PermissionRequest) (PermissionDecision, error) {
		return PermissionAllowOnce, nil
	})
	ctx := context.Background()

	// Test echo terminal
	kml := `<tool name="terminal"><command>echo "hello from terminal"</command></tool>`
	res, err := exec.Execute(ctx, kml)
	if err != nil || len(res) != 1 || !res[0].Success {
		t.Fatalf("terminal execution failed: %v, res: %+v", err, res)
	}

	if !strings.Contains(res[0].Output, "hello from terminal") {
		t.Errorf("terminal output unexpected: %s", res[0].Output)
	}

	// Test Close callback hook
	var closedSession string
	exec.OnClose(func(sessionID string) {
		closedSession = sessionID
	})

	exec.Close("sess_test_close")
	if closedSession != "sess_test_close" {
		t.Errorf("expected closedSession to be 'sess_test_close', got '%s'", closedSession)
	}
}

func TestOpenBrowserTool(t *testing.T) {
	orig := openURLFunc
	defer func() { openURLFunc = orig }()

	var opened []string
	openURLFunc = func(rawURL string) error {
		opened = append(opened, rawURL)
		return nil
	}

	exec := NewKyronixExecuter(t.TempDir())
	ctx := context.Background()

	res, err := exec.Execute(ctx, `<tool name="open_browser"><url>https://example.com/docs</url><mode>system</mode></tool>`)
	if err != nil || len(res) != 1 || !res[0].Success {
		t.Fatalf("open_browser failed: err=%v res=%+v", err, res)
	}
	res2, err := exec.Execute(ctx, `<tool name="navigate"><url>http://localhost:3000</url><mode>system</mode></tool>`)
	if err != nil || len(res2) != 1 || !res2[0].Success {
		t.Fatalf("navigate failed: err=%v res=%+v", err, res2)
	}
	if len(opened) != 2 || opened[0] != "https://example.com/docs" || opened[1] != "http://localhost:3000" {
		t.Fatalf("unexpected opened URLs: %+v", opened)
	}

	badRes, err := exec.Execute(ctx, `<tool name="open_browser"><url>javascript:alert(1)</url></tool>`)
	if err != nil || len(badRes) != 1 || badRes[0].Success {
		t.Fatalf("expected invalid scheme to fail, got: %+v", badRes)
	}

	if got := resolveBrowserSelector("@e1"); got != `[data-kyronix-ref="e1"]` {
		t.Fatalf("expected @e1 ref selector, got %q", got)
	}
	if got := resolveBrowserSelector("e12"); got != `[data-kyronix-ref="e12"]` {
		t.Fatalf("expected e12 ref selector, got %q", got)
	}
	if got := resolveBrowserSelector("#submit-btn"); got != "#submit-btn" {
		t.Fatalf("expected CSS selector unchanged, got %q", got)
	}
}
