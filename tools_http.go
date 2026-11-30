package executor

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func handleHTTPRequest() ToolHandler {
	client := &http.Client{Timeout: 30 * time.Second}

	return func(ctx context.Context, args map[string]string) (string, error) {
		url := args["url"]
		if url == "" {
			return "", fmt.Errorf("http_request: url is required")
		}

		method := strings.ToUpper(args["method"])
		if method == "" {
			method = http.MethodGet
		}

		var reqBody io.Reader
		if body, ok := args["body"]; ok && body != "" {
			reqBody = bytes.NewReader([]byte(body))
		}

		req, err := http.NewRequestWithContext(ctx, method, url, reqBody)
		if err != nil {
			return "", fmt.Errorf("http_request create request failed: %w", err)
		}

		if headersStr, ok := args["headers"]; ok && headersStr != "" {
			for _, line := range strings.Split(headersStr, "\n") {
				parts := strings.SplitN(line, ":", 2)
				if len(parts) == 2 {
					req.Header.Set(strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]))
				}
			}
		}

		resp, err := client.Do(req)
		if err != nil {
			return "", fmt.Errorf("http_request execution failed: %w", err)
		}
		defer resp.Body.Close()

		respBytes, err := io.ReadAll(resp.Body)
		if err != nil {
			return "", fmt.Errorf("http_request read body failed: %w", err)
		}

		return string(respBytes), nil
	}
}
