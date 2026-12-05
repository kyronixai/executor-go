package executor

import (
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
)

var openURLFunc = launchOSBrowser

func launchOSBrowser(rawURL string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL).Start()
	case "darwin":
		return exec.Command("open", rawURL).Start()
	default:
		return exec.Command("xdg-open", rawURL).Start()
	}
}

func handleOpenBrowser() ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		rawURL := strings.TrimSpace(args["url"])
		if rawURL == "" {
			rawURL = strings.TrimSpace(args["link"])
		}
		if rawURL == "" {
			rawURL = strings.TrimSpace(args["href"])
		}
		if rawURL == "" {
			return "", fmt.Errorf("open_browser requires a url argument")
		}

		parsed, err := url.Parse(rawURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return "", fmt.Errorf("invalid http/https url: %s", rawURL)
		}

		if err := openURLFunc(parsed.String()); err != nil {
			return "", fmt.Errorf("failed to open browser: %w", err)
		}

		return fmt.Sprintf("Opened browser at %s", parsed.String()), nil
	}
}
