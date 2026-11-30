package executor

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func resolvePath(basePath, targetPath string) string {
	if targetPath == "" {
		return basePath
	}
	if filepath.IsAbs(targetPath) {
		return filepath.Clean(targetPath)
	}
	if basePath != "" {
		return filepath.Clean(filepath.Join(basePath, targetPath))
	}
	return filepath.Clean(targetPath)
}

func handleReadFile(basePath string) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		p := resolvePath(basePath, args["path"])
		data, err := os.ReadFile(p)
		if err != nil {
			return "", fmt.Errorf("read_file failed: %w", err)
		}
		return string(data), nil
	}
}

func handleWriteFile(basePath string) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		p := resolvePath(basePath, args["path"])
		content := args["content"]
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			return "", fmt.Errorf("write_file mkdir failed: %w", err)
		}
		if err := os.WriteFile(p, []byte(content), 0644); err != nil {
			return "", fmt.Errorf("write_file failed: %w", err)
		}
		return fmt.Sprintf("Successfully wrote %d bytes to %s", len(content), p), nil
	}
}

func handleDeleteFile(basePath string) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		p := resolvePath(basePath, args["path"])
		if err := os.RemoveAll(p); err != nil {
			return "", fmt.Errorf("delete_file failed: %w", err)
		}
		return fmt.Sprintf("Successfully deleted %s", p), nil
	}
}

func handleMoveFile(basePath string) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		src := resolvePath(basePath, args["source"])
		dst := resolvePath(basePath, args["destination"])
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return "", fmt.Errorf("move_file mkdir failed: %w", err)
		}
		if err := os.Rename(src, dst); err != nil {
			return "", fmt.Errorf("move_file failed: %w", err)
		}
		return fmt.Sprintf("Successfully moved %s to %s", src, dst), nil
	}
}

func handleCopyFile(basePath string) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		src := resolvePath(basePath, args["source"])
		dst := resolvePath(basePath, args["destination"])
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return "", fmt.Errorf("copy_file mkdir failed: %w", err)
		}
		in, err := os.Open(src)
		if err != nil {
			return "", fmt.Errorf("copy_file open source failed: %w", err)
		}
		defer in.Close()

		out, err := os.Create(dst)
		if err != nil {
			return "", fmt.Errorf("copy_file create destination failed: %w", err)
		}
		defer out.Close()

		if _, err := io.Copy(out, in); err != nil {
			return "", fmt.Errorf("copy_file failed: %w", err)
		}
		return fmt.Sprintf("Successfully copied %s to %s", src, dst), nil
	}
}

func handleListDir(basePath string) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		p := resolvePath(basePath, args["path"])
		if p == "" {
			p = "."
		}
		entries, err := os.ReadDir(p)
		if err != nil {
			return "", fmt.Errorf("list_dir failed: %w", err)
		}
		var list []string
		for _, entry := range entries {
			kind := "file"
			if entry.IsDir() {
				kind = "dir"
			}
			list = append(list, fmt.Sprintf("%s (%s)", entry.Name(), kind))
		}
		return strings.Join(list, "\n"), nil
	}
}

func handleCreateDir(basePath string) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		p := resolvePath(basePath, args["path"])
		if err := os.MkdirAll(p, 0755); err != nil {
			return "", fmt.Errorf("create_dir failed: %w", err)
		}
		return fmt.Sprintf("Successfully created directory %s", p), nil
	}
}

func handleReadLines(basePath string) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		p := resolvePath(basePath, args["path"])
		data, err := os.ReadFile(p)
		if err != nil {
			return "", fmt.Errorf("read_lines failed: %w", err)
		}

		lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
		from, _ := strconv.Atoi(args["from"])
		to, _ := strconv.Atoi(args["to"])

		if from < 1 {
			from = 1
		}
		if to < from {
			to = from
		}
		if from > len(lines) {
			return "", nil
		}
		if to > len(lines) {
			to = len(lines)
		}

		selected := lines[from-1 : to]
		return strings.Join(selected, "\n"), nil
	}
}

func handleModifyLine(basePath string) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		p := resolvePath(basePath, args["path"])
		data, err := os.ReadFile(p)
		if err != nil {
			return "", fmt.Errorf("modify_line failed: %w", err)
		}

		lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
		replacement := strings.Split(strings.ReplaceAll(args["content"], "\r\n", "\n"), "\n")

		startStr := args["startline"]
		endStr := args["endline"]
		if startStr != "" && endStr != "" {
			start, _ := strconv.Atoi(startStr)
			end, _ := strconv.Atoi(endStr)
			if start < 1 {
				start = 1
			}
			if end < start {
				end = start
			}
			if start-1 > len(lines) {
				start = len(lines) + 1
			}
			if end > len(lines) {
				end = len(lines)
			}
			var newLines []string
			newLines = append(newLines, lines[:start-1]...)
			newLines = append(newLines, replacement...)
			if end < len(lines) {
				newLines = append(newLines, lines[end:]...)
			}
			lines = newLines
		} else {
			lineKey := args["modifiedLineNum"]
			if lineKey == "" {
				lineKey = args["line"]
			}
			lineNum, _ := strconv.Atoi(lineKey)
			if lineNum < 1 {
				lineNum = 1
			}
			idx := lineNum - 1
			var newLines []string
			if idx > len(lines) {
				idx = len(lines)
			}
			newLines = append(newLines, lines[:idx]...)
			newLines = append(newLines, replacement...)
			if idx+1 < len(lines) {
				newLines = append(newLines, lines[idx+1:]...)
			}
			lines = newLines
		}

		if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")), 0644); err != nil {
			return "", fmt.Errorf("modify_line write failed: %w", err)
		}
		return fmt.Sprintf("Successfully modified %s", p), nil
	}
}

func handleDeleteLine(basePath string) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		p := resolvePath(basePath, args["path"])
		data, err := os.ReadFile(p)
		if err != nil {
			return "", fmt.Errorf("delete_line failed: %w", err)
		}

		lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
		lineKey := args["deleteLineNum"]
		if lineKey == "" {
			lineKey = args["line"]
		}
		lineNum, _ := strconv.Atoi(lineKey)
		if lineNum < 1 {
			lineNum = 1
		}
		idx := lineNum - 1
		if idx < len(lines) {
			lines = append(lines[:idx], lines[idx+1:]...)
		}

		if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")), 0644); err != nil {
			return "", fmt.Errorf("delete_line write failed: %w", err)
		}
		return fmt.Sprintf("Successfully deleted line from %s", p), nil
	}
}

func handleWriteInBetween(basePath string) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		p := resolvePath(basePath, args["path"])
		data, err := os.ReadFile(p)
		if err != nil {
			return "", fmt.Errorf("write_in_between failed: %w", err)
		}

		lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
		insertAfterStr := args["linebefore"]
		if insertAfterStr == "" {
			insertAfterStr = args["line"]
		}
		insertAfter, _ := strconv.Atoi(insertAfterStr)
		if insertAfter < 0 {
			insertAfter = 0
		}
		if insertAfter > len(lines) {
			insertAfter = len(lines)
		}

		newLines := strings.Split(strings.ReplaceAll(args["content"], "\r\n", "\n"), "\n")
		var result []string
		result = append(result, lines[:insertAfter]...)
		result = append(result, newLines...)
		result = append(result, lines[insertAfter:]...)

		if err := os.WriteFile(p, []byte(strings.Join(result, "\n")), 0644); err != nil {
			return "", fmt.Errorf("write_in_between write failed: %w", err)
		}
		return fmt.Sprintf("Successfully inserted content in %s", p), nil
	}
}
