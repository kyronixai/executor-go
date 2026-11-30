package executor

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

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
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr

		err := cmd.Run()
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
