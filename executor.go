package executor

import (
	"context"
	"fmt"
	"sync"
)

type ExecutionResult struct {
	Tool    string            `json:"tool"`
	Args    map[string]string `json:"args"`
	Output  string            `json:"output"`
	Success bool              `json:"success"`
	Error   string            `json:"error,omitempty"`
}

type CommandOutputHandler func(command, chunk string, done bool)

type KyronixExecuter struct {
	mu             sync.RWMutex
	registry       *ToolRegistry
	closeListeners []func(sessionID string)
	basePath       string
	perm           *permissionManager
	cmdOutputFn    CommandOutputHandler
	browser        *browserSession
}

// KyronixExecutor is an alias for KyronixExecuter for standard English spelling.
type KyronixExecutor = KyronixExecuter

func NewKyronixExecutor(basePath ...string) *KyronixExecutor {
	return NewKyronixExecuter(basePath...)
}

func NewKyronixExecuter(basePath ...string) *KyronixExecuter {
	bp := ""
	if len(basePath) > 0 {
		bp = basePath[0]
	}

	exec := &KyronixExecuter{
		registry: NewToolRegistry(),
		basePath: bp,
		perm:     newPermissionManager(),
		browser:  &browserSession{},
	}

	exec.registerDefaultTools(bp)
	return exec
}

func (e *KyronixExecuter) registerDefaultTools(basePath string) {
	// Filesystem tools
	e.registry.Register("read_file", handleReadFile(basePath))
	e.registry.Register("write_file", handleWriteFile(basePath))
	e.registry.Register("delete_file", handleDeleteFile(basePath))
	e.registry.Register("move_file", handleMoveFile(basePath))
	e.registry.Register("copy_file", handleCopyFile(basePath))
	e.registry.Register("list_dir", handleListDir(basePath))
	e.registry.Register("create_dir", handleCreateDir(basePath))
	e.registry.Register("read_lines", handleReadLines(basePath))
	e.registry.Register("modify_line_between", handleModifyLine(basePath))
	e.registry.Register("delete_line", handleDeleteLine(basePath))
	e.registry.Register("write_in_between", handleWriteInBetween(basePath))

	// Terminal tools
	e.registry.Register("terminal", handleTerminal(basePath))

	// Git tools
	e.registry.Register("git_clone", handleGitClone(basePath))
	e.registry.Register("git_commit", handleGitCommit(basePath))
	e.registry.Register("git_branch", handleGitBranch(basePath))

	// HTTP tool
	e.registry.Register("http_request", handleHTTPRequest())

	// Browser tools
	e.registry.Register("open_browser", handleOpenBrowser(e.browser))
	e.registry.Register("navigate", handleOpenBrowser(e.browser))
	e.registry.Register("browser_snapshot", handleBrowserRead(e.browser))
	e.registry.Register("snapshot", handleBrowserRead(e.browser))
	e.registry.Register("browser_click", handleBrowserClick(e.browser))
	e.registry.Register("click", handleBrowserClick(e.browser))
	e.registry.Register("browser_type", handleBrowserType(e.browser))
	e.registry.Register("type", handleBrowserType(e.browser))
	e.registry.Register("browser_fill", handleBrowserType(e.browser))
	e.registry.Register("fill", handleBrowserType(e.browser))
	e.registry.Register("browser_screenshot", handleBrowserScreenshot(basePath, e.browser))
	e.registry.Register("screenshot", handleBrowserScreenshot(basePath, e.browser))
	e.registry.Register("browser_read", handleBrowserRead(e.browser))
	e.registry.Register("read_page", handleBrowserRead(e.browser))
}

func (e *KyronixExecuter) Register(name string, handler ToolHandler) {
	e.registry.Register(name, handler)
}

func (e *KyronixExecuter) OnClose(callback func(sessionID string)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closeListeners = append(e.closeListeners, callback)
}

func (e *KyronixExecuter) OnPermissionRequest(fn PermissionHandler) {
	e.perm.SetHandler(fn)
}

func (e *KyronixExecuter) OnCommandOutput(fn CommandOutputHandler) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cmdOutputFn = fn
}

func (e *KyronixExecuter) SubmitPermissionDecision(requestID string, decision PermissionDecision) bool {
	return e.perm.SubmitDecision(requestID, decision)
}

func (e *KyronixExecuter) ResetSessionPermissions() {
	e.perm.ResetSession()
}

func (e *KyronixExecuter) ExportAlwaysAllowRules() []string {
	return e.perm.ExportAlwaysAllowRules()
}

func (e *KyronixExecuter) ImportAlwaysAllowRules(rules []string) {
	e.perm.ImportAlwaysAllowRules(rules)
}

func (e *KyronixExecuter) Close(sessionID ...string) {
	e.perm.ResetSession()
	if e.browser != nil {
		e.browser.Close()
	}
	e.mu.RLock()
	defer e.mu.RUnlock()

	sid := ""
	if len(sessionID) > 0 {
		sid = sessionID[0]
	}

	for _, listener := range e.closeListeners {
		listener(sid)
	}
}

func (e *KyronixExecuter) ExecuteKML(ctx context.Context, kml string, basePathOverride ...string) ([]ExecutionResult, error) {
	return e.Execute(ctx, kml, basePathOverride...)
}

func (e *KyronixExecuter) Execute(ctx context.Context, kml string, basePathOverride ...string) ([]ExecutionResult, error) {
	calls, err := ParseKML(kml)
	if err != nil {
		return nil, fmt.Errorf("failed to parse KML: %w", err)
	}

	bp := e.basePath
	if len(basePathOverride) > 0 && basePathOverride[0] != "" {
		bp = basePathOverride[0]
	}

	results := make([]ExecutionResult, 0, len(calls))
	for _, call := range calls {
		handler, err := e.registry.Get(call.Tool)
		if err != nil {
			results = append(results, ExecutionResult{
				Tool:    call.Tool,
				Args:    call.Args,
				Success: false,
				Error:   err.Error(),
			})
			continue
		}

		// Adjust relative paths in args if basePath is provided
		if bp != "" {
			for k, v := range call.Args {
				if k == "path" || k == "source" || k == "destination" || k == "directory" || k == "cwd" {
					call.Args[k] = resolvePath(bp, v)
				}
			}
		}

		if pErr := e.perm.CheckCommandPermission(ctx, call.Tool, call.Args); pErr != nil {
			results = append(results, ExecutionResult{
				Tool:    call.Tool,
				Args:    call.Args,
				Success: false,
				Error:   pErr.Error(),
			})
			continue
		}

		e.mu.RLock()
		cmdOutFn := e.cmdOutputFn
		e.mu.RUnlock()
		execCtx := withCommandOutputHandler(ctx, cmdOutFn)

		out, hErr := handler(execCtx, call.Args)
		if hErr != nil {
			results = append(results, ExecutionResult{
				Tool:    call.Tool,
				Args:    call.Args,
				Output:  out,
				Success: false,
				Error:   hErr.Error(),
			})
		} else {
			results = append(results, ExecutionResult{
				Tool:    call.Tool,
				Args:    call.Args,
				Output:  out,
				Success: true,
			})
		}
	}

	return results, nil
}
