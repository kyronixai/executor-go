package executor

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

type cmdOutputCtxKey struct{}

func withCommandOutputHandler(ctx context.Context, fn CommandOutputHandler) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, cmdOutputCtxKey{}, fn)
}

type streamWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
	fn  func(chunk string)
}

func (w *streamWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	n, err := w.buf.Write(p)
	w.mu.Unlock()
	if n > 0 && w.fn != nil {
		w.fn(string(p[:n]))
	}
	return n, err
}

func handleTerminal(basePath string) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		cmdStr := strings.TrimSpace(args["command"])
		if cmdStr == "" {
			return "", fmt.Errorf("terminal command cannot be empty")
		}

		cwd := resolvePath(basePath, args["cwd"])

		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()

		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			shell := args["shell"]
			if shell == "bash" {
				cmd = exec.CommandContext(ctx, "bash", "-c", cmdStr)
			} else {
				cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", cmdStr)
			}
		} else {
			cmd = exec.CommandContext(ctx, "sh", "-c", cmdStr)
		}

		if cwd != "" {
			cmd.Dir = cwd
		}

		var stdout, stderr bytes.Buffer
		onOutput, _ := ctx.Value(cmdOutputCtxKey{}).(CommandOutputHandler)
		if onOutput != nil {
			onOutput(cmdStr, "", false)
			var mu sync.Mutex
			emit := func(chunk string) {
				onOutput(cmdStr, chunk, false)
			}
			cmd.Stdout = io.MultiWriter(&streamWriter{mu: &mu, buf: &stdout, fn: emit})
			cmd.Stderr = io.MultiWriter(&streamWriter{mu: &mu, buf: &stderr, fn: emit})
		} else {
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
		}

		err := cmd.Run()
		if onOutput != nil {
			onOutput(cmdStr, "", true)
		}
		output := strings.TrimSpace(stdout.String())
		errOutput := strings.TrimSpace(stderr.String())

		combined := output
		if errOutput != "" {
			if combined != "" {
				combined += "\n" + errOutput
			} else {
				combined = errOutput
			}
		}

		if err != nil {
			return combined, fmt.Errorf("command execution failed (%w): %s", err, combined)
		}

		return combined, nil
	}
}
