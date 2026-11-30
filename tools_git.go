package executor

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

func runGitCommand(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	out := strings.TrimSpace(stdout.String())
	if err != nil {
		errStr := strings.TrimSpace(stderr.String())
		if errStr != "" {
			return errStr, fmt.Errorf("git %s failed: %s (%w)", args[0], errStr, err)
		}
		return out, fmt.Errorf("git %s failed: %w", args[0], err)
	}
	return out, nil
}

func handleGitClone(basePath string) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		repo := args["repository"]
		if repo == "" {
			return "", fmt.Errorf("git_clone repository is required")
		}
		dir := resolvePath(basePath, args["directory"])
		cmdArgs := []string{"clone", repo}
		if dir != "" {
			cmdArgs = append(cmdArgs, dir)
		}
		cwd := resolvePath(basePath, args["cwd"])
		return runGitCommand(ctx, cwd, cmdArgs...)
	}
}

func handleGitCommit(basePath string) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		msg := args["message"]
		if msg == "" {
			msg = "Update files"
		}
		cwd := resolvePath(basePath, args["cwd"])
		_, _ = runGitCommand(ctx, cwd, "add", "-A")
		return runGitCommand(ctx, cwd, "commit", "-m", msg)
	}
}

func handleGitBranch(basePath string) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		name := args["name"]
		create := args["create"] == "true"
		cwd := resolvePath(basePath, args["cwd"])

		if create && name != "" {
			return runGitCommand(ctx, cwd, "checkout", "-b", name)
		} else if name != "" {
			return runGitCommand(ctx, cwd, "checkout", name)
		}
		return runGitCommand(ctx, cwd, "branch", "-a")
	}
}
