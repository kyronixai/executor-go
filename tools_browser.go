package executor

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/chromedp"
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

type browserSession struct {
	mu          sync.Mutex
	allocCancel context.CancelFunc
	ctx         context.Context
	ctxCancel   context.CancelFunc
}

func (b *browserSession) ensureContext() (context.Context, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.ctx != nil && b.ctx.Err() == nil {
		return b.ctx, nil
	}

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", false),
		chromedp.Flag("disable-gpu", false),
	)
	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), opts...)
	ctx, ctxCancel := chromedp.NewContext(allocCtx)
	if err := chromedp.Do(ctx); err != nil {
		ctxCancel()
		allocCancel()
		return nil, err
	}
	b.allocCancel = allocCancel
	b.ctx = ctx
	b.ctxCancel = ctxCancel
	return b.ctx, nil
}

func (b *browserSession) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ctxCancel != nil {
		b.ctxCancel()
		b.ctxCancel = nil
	}
	if b.allocCancel != nil {
		b.allocCancel()
		b.allocCancel = nil
	}
	b.ctx = nil
}

func handleOpenBrowser(bs *browserSession) ToolHandler {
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

		if strings.EqualFold(strings.TrimSpace(args["mode"]), "system") || bs == nil {
			if err := openURLFunc(parsed.String()); err != nil {
				return "", fmt.Errorf("failed to open browser: %w", err)
			}
			return fmt.Sprintf("Opened browser at %s", parsed.String()), nil
		}

		bCtx, err := bs.ensureContext()
		if err != nil {
			// Fallback to OS default browser if Chrome/Edge executable is unavailable
			if fbErr := openURLFunc(parsed.String()); fbErr != nil {
				return "", fmt.Errorf("failed to open browser: %w (fallback: %v)", err, fbErr)
			}
			return fmt.Sprintf("Opened system browser at %s", parsed.String()), nil
		}

		runCtx, cancel := context.WithTimeout(bCtx, 30*time.Second)
		defer cancel()
		if err := chromedp.Do(runCtx,
			chromedp.Navigate(parsed.String()),
			chromedp.WaitReady("body"),
		); err != nil {
			return "", fmt.Errorf("browser navigate failed: %w", err)
		}
		title, _ := chromedp.Run(runCtx, chromedp.Title())
		currentURL, _ := chromedp.Run(runCtx, chromedp.Location())
		if currentURL == "" {
			currentURL = parsed.String()
		}
		return fmt.Sprintf("Opened %s (title: %q)", currentURL, title), nil
	}
}

func handleBrowserClick(bs *browserSession) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		selector := strings.TrimSpace(args["selector"])
		if selector == "" {
			return "", fmt.Errorf("browser_click requires a selector argument")
		}
		bCtx, err := bs.ensureContext()
		if err != nil {
			return "", fmt.Errorf("browser not available: %w", err)
		}
		runCtx, cancel := context.WithTimeout(bCtx, 15*time.Second)
		defer cancel()
		if err := chromedp.Do(runCtx,
			chromedp.WaitVisible(selector),
			chromedp.Click(selector),
		); err != nil {
			return "", fmt.Errorf("browser_click failed: %w", err)
		}
		return fmt.Sprintf("Clicked element %s", selector), nil
	}
}

func handleBrowserType(bs *browserSession) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		selector := strings.TrimSpace(args["selector"])
		text := args["text"]
		if selector == "" {
			return "", fmt.Errorf("browser_type requires a selector argument")
		}
		bCtx, err := bs.ensureContext()
		if err != nil {
			return "", fmt.Errorf("browser not available: %w", err)
		}
		runCtx, cancel := context.WithTimeout(bCtx, 15*time.Second)
		defer cancel()
		if err := chromedp.Do(runCtx,
			chromedp.WaitVisible(selector),
			chromedp.SetValue(selector, ""),
			chromedp.SendKeys(selector, text),
		); err != nil {
			return "", fmt.Errorf("browser_type failed: %w", err)
		}
		return fmt.Sprintf("Typed into %s", selector), nil
	}
}

func handleBrowserScreenshot(basePath string, bs *browserSession) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		bCtx, err := bs.ensureContext()
		if err != nil {
			return "", fmt.Errorf("browser not available: %w", err)
		}
		outPath := strings.TrimSpace(args["path"])
		if outPath == "" {
			outPath = fmt.Sprintf("screenshots/screenshot_%d.png", time.Now().Unix())
		}
		absPath := resolvePath(basePath, outPath)
		if err := os.MkdirAll(filepath.Dir(absPath), 0755); err != nil {
			return "", fmt.Errorf("failed to create screenshot directory: %w", err)
		}

		runCtx, cancel := context.WithTimeout(bCtx, 20*time.Second)
		defer cancel()
		buf, err := chromedp.Run(runCtx, chromedp.FullScreenshot(100))
		if err != nil {
			return "", fmt.Errorf("browser_screenshot failed: %w", err)
		}
		if err := os.WriteFile(absPath, buf, 0644); err != nil {
			return "", fmt.Errorf("failed to write screenshot: %w", err)
		}
		return fmt.Sprintf("Saved screenshot to %s (%d bytes)", filepath.ToSlash(absPath), len(buf)), nil
	}
}

func handleBrowserRead(bs *browserSession) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		bCtx, err := bs.ensureContext()
		if err != nil {
			return "", fmt.Errorf("browser not available: %w", err)
		}
		runCtx, cancel := context.WithTimeout(bCtx, 15*time.Second)
		defer cancel()
		title, _ := chromedp.Run(runCtx, chromedp.Title())
		currentURL, _ := chromedp.Run(runCtx, chromedp.Location())
		bodyText, err := chromedp.Run(runCtx, chromedp.Evaluate[string](`document.body ? document.body.innerText : ""`))
		if err != nil {
			return "", fmt.Errorf("browser_read failed: %w", err)
		}
		bodyText = strings.TrimSpace(bodyText)
		if len(bodyText) > 8000 {
			bodyText = bodyText[:8000] + "\n...[truncated]"
		}
		return fmt.Sprintf("URL: %s\nTitle: %s\n\n%s", currentURL, title, bodyText), nil
	}
}
