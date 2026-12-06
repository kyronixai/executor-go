package executor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/chromedp"
)

var openURLFunc = launchOSBrowser
var refPattern = regexp.MustCompile(`^@?(e\d+)$`)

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

func resolveBrowserSelector(raw string) string {
	s := strings.TrimSpace(raw)
	if m := refPattern.FindStringSubmatch(s); len(m) == 2 {
		return fmt.Sprintf(`[data-kyronix-ref="%s"]`, m[1])
	}
	return s
}

const snapshotJS = `(() => {
  document.querySelectorAll('[data-kyronix-ref]').forEach(el => el.removeAttribute('data-kyronix-ref'));
  const selectors = [
    'a[href]', 'button', 'input', 'textarea', 'select',
    '[role="button"]', '[role="link"]', '[role="textbox"]',
    '[role="checkbox"]', '[role="menuitem"]', '[contenteditable="true"]'
  ];
  const seen = new Set();
  const lines = [];
  let idx = 1;

  for (const el of document.querySelectorAll(selectors.join(','))) {
    if (seen.has(el)) continue;
    seen.add(el);
    const style = window.getComputedStyle(el);
    if (style.display === 'none' || style.visibility === 'hidden') continue;
    const rect = el.getBoundingClientRect();
    if (rect.width === 0 && rect.height === 0) continue;

    const ref = 'e' + idx++;
    el.setAttribute('data-kyronix-ref', ref);

    const tag = el.tagName.toLowerCase();
    const role = el.getAttribute('role') || '';
    const type = el.getAttribute('type') || '';
    const placeholder = el.getAttribute('placeholder') || '';
    const aria = el.getAttribute('aria-label') || '';
    const name = el.getAttribute('name') || '';
    const val = (tag === 'input' || tag === 'textarea' || tag === 'select') ? (el.value || '') : '';
    const text = (el.innerText || el.textContent || '').replace(/\s+/g, ' ').trim().slice(0, 60);

    const attrs = [];
    if (role && role !== tag) attrs.push('role="' + role + '"');
    if (type) attrs.push('type="' + type + '"');
    if (name) attrs.push('name="' + name + '"');
    if (placeholder) attrs.push('placeholder="' + placeholder + '"');
    if (aria) attrs.push('aria-label="' + aria + '"');
    if (val) attrs.push('value="' + val.slice(0, 40) + '"');

    const attrStr = attrs.length ? ' ' + attrs.join(' ') : '';
    const labelStr = text ? ' "' + text + '"' : '';
    lines.push('@' + ref + ' [' + tag + attrStr + ']' + labelStr);
    if (idx > 80) break;
  }

  const bodyText = (document.body ? document.body.innerText : '').trim().slice(0, 4000);
  return JSON.stringify({
    url: window.location.href,
    title: document.title,
    elements: lines,
    text: bodyText
  });
})()`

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

func captureSnapshot(runCtx context.Context) (string, error) {
	raw, err := chromedp.Run(runCtx, chromedp.Evaluate[string](snapshotJS))
	if err != nil {
		return "", err
	}
	return formatSnapshotJSON(raw), nil
}

func unmarshalJSONString(raw string, dst any) error {
	return json.Unmarshal([]byte(raw), dst)
}

func formatSnapshotJSON(raw string) string {
	// Lightweight parse without importing encoding/json? Actually encoding/json is already standard, let's keep it clean:
	type snap struct {
		URL      string   `json:"url"`
		Title    string   `json:"title"`
		Elements []string `json:"elements"`
		Text     string   `json:"text"`
	}
	var s snap
	if err := unmarshalJSONString(raw, &s); err != nil {
		return raw
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("URL: %s\nTitle: %s\n\nInteractive Elements:\n", s.URL, s.Title))
	if len(s.Elements) == 0 {
		sb.WriteString("(none)\n")
	} else {
		for _, el := range s.Elements {
			sb.WriteString(el)
			sb.WriteByte('\n')
		}
	}
	if s.Text != "" {
		sb.WriteString("\nPage Text:\n")
		sb.WriteString(s.Text)
	}
	return sb.String()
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
		snap, snapErr := captureSnapshot(runCtx)
		if snapErr == nil && snap != "" {
			return snap, nil
		}
		title, _ := chromedp.Run(runCtx, chromedp.Title())
		currentURL, _ := chromedp.Run(runCtx, chromedp.Location())
		return fmt.Sprintf("Opened %s (title: %q)", currentURL, title), nil
	}
}

func handleBrowserClick(bs *browserSession) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		rawSel := strings.TrimSpace(args["ref"])
		if rawSel == "" {
			rawSel = strings.TrimSpace(args["selector"])
		}
		sel := resolveBrowserSelector(rawSel)
		if sel == "" {
			return "", fmt.Errorf("browser_click requires a ref (e.g. @e1) or selector argument")
		}
		bCtx, err := bs.ensureContext()
		if err != nil {
			return "", fmt.Errorf("browser not available: %w", err)
		}
		runCtx, cancel := context.WithTimeout(bCtx, 15*time.Second)
		defer cancel()
		if err := chromedp.Do(runCtx,
			chromedp.WaitVisible(sel),
			chromedp.Click(sel),
		); err != nil {
			return "", fmt.Errorf("browser_click failed for %s: %w", rawSel, err)
		}
		time.Sleep(150 * time.Millisecond)
		if snap, sErr := captureSnapshot(runCtx); sErr == nil && snap != "" {
			return fmt.Sprintf("Clicked %s\n\n%s", rawSel, snap), nil
		}
		return fmt.Sprintf("Clicked element %s", rawSel), nil
	}
}

func handleBrowserType(bs *browserSession) ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		rawSel := strings.TrimSpace(args["ref"])
		if rawSel == "" {
			rawSel = strings.TrimSpace(args["selector"])
		}
		sel := resolveBrowserSelector(rawSel)
		text := args["text"]
		if text == "" {
			text = args["value"]
		}
		if sel == "" {
			return "", fmt.Errorf("browser_type requires a ref (e.g. @e1) or selector argument")
		}
		bCtx, err := bs.ensureContext()
		if err != nil {
			return "", fmt.Errorf("browser not available: %w", err)
		}
		runCtx, cancel := context.WithTimeout(bCtx, 15*time.Second)
		defer cancel()

		// Clear existing value cleanly for React/Vue controlled inputs before typing
		clearScript := fmt.Sprintf(`(() => {
			const el = document.querySelector(%q);
			if (!el) return false;
			el.focus();
			const proto = el.tagName === 'TEXTAREA' ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
			const setter = Object.getOwnPropertyDescriptor(proto, 'value')?.set;
			if (setter) setter.call(el, '');
			else el.value = '';
			el.dispatchEvent(new Event('input', { bubbles: true }));
			return true;
		})()`, sel)

		if err := chromedp.Do(runCtx, chromedp.WaitVisible(sel)); err != nil {
			return "", fmt.Errorf("browser_type failed waiting for %s: %w", rawSel, err)
		}
		_, _ = chromedp.Run(runCtx, chromedp.Evaluate[bool](clearScript))
		if err := chromedp.Do(runCtx, chromedp.SendKeys(sel, text)); err != nil {
			return "", fmt.Errorf("browser_type failed typing into %s: %w", rawSel, err)
		}
		time.Sleep(150 * time.Millisecond)
		if snap, sErr := captureSnapshot(runCtx); sErr == nil && snap != "" {
			return fmt.Sprintf("Typed %q into %s\n\n%s", text, rawSel, snap), nil
		}
		return fmt.Sprintf("Typed into %s", rawSel), nil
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
		snap, err := captureSnapshot(runCtx)
		if err != nil {
			return "", fmt.Errorf("browser_snapshot failed: %w", err)
		}
		return snap, nil
	}
}
