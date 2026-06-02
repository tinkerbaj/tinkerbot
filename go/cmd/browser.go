package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

// findBrowserPath locates a Chromium-based browser for headless screenshot use.
// CloakBrowser is always preferred — it is checked first and exclusively via
// findCloakBrowserPath. Only falls back to other browsers if CloakBrowser is absent.
func findBrowserPath() string {
	// Always try CloakBrowser first.
	if p := findCloakBrowserPath(); p != "" {
		return p
	}

	// Fallback to other Chromium-based browsers for headless screenshot.
	candidates := []string{
		filepath.Join(os.Getenv("ProgramFiles"), "Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "Microsoft", "Edge", "Application", "msedge.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "Microsoft", "Edge", "Application", "msedge.exe"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "Edge", "Application", "msedge.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "BraveSoftware", "Brave-Browser", "Application", "brave.exe"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "BraveSoftware", "Brave-Browser", "Application", "brave.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "Chromium", "Application", "chrome.exe"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Chromium", "Application", "chrome.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "Opera", "launcher.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "Vivaldi", "Application", "vivaldi.exe"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Vivaldi", "Application", "vivaldi.exe"),
	}
	for _, p := range candidates {
		if p == "" {
			continue
		}
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	for _, name := range []string{"chrome", "chromium", "brave", "msedge", "edge", "opera", "vivaldi"} {
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}

// allocOptions builds chromedp allocator options for CloakBrowser.
// headless=false opens a visible browser window; headless=true runs silently.
func allocOptions(headless bool) ([]chromedp.ExecAllocatorOption, error) {
	browserPath := findBrowserPath()
	if browserPath == "" {
		return nil, fmt.Errorf("no browser found — install CloakBrowser (github.com/CloakHQ/CloakBrowser) or set CLOAK_BROWSER_PATH")
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(browserPath),
		chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-dev-shm-usage", true),
		chromedp.Flag("window-size", "1920,1080"),
	)
	if headless {
		opts = append(opts,
			chromedp.Flag("headless", true),
			chromedp.Flag("disable-gpu", true),
		)
	} else {
		// Visible mode — CloakBrowser window opens so the user can watch navigation.
		opts = append(opts,
			chromedp.Flag("headless", false),
			chromedp.Flag("start-maximized", true),
		)
	}
	return opts, nil
}

// takeBrowserScreenshot navigates url in CloakBrowser, waits for the page,
// saves a PNG to a temp file and returns the path.
// headless=true: silent background. headless=false: visible CloakBrowser window.
func takeBrowserScreenshot(url string, headless bool) string {
	dir := filepath.Join(os.TempDir(), "deepseek-screenshots")
	_ = os.MkdirAll(dir, 0o755)
	outPath := filepath.Join(dir, fmt.Sprintf("screenshot-%d.png", time.Now().UnixMilli()))

	opts, err := allocOptions(headless)
	if err != nil {
		return "error: " + err.Error()
	}

	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), opts...)
	defer allocCancel()
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var buf []byte
	if err := chromedp.Run(ctx,
		chromedp.Navigate(url),
		chromedp.WaitReady("body"),
		chromedp.Sleep(2*time.Second),
		chromedp.CaptureScreenshot(&buf),
	); err != nil {
		return fmt.Sprintf("screenshot error: %v", err)
	}

	if err := os.WriteFile(outPath, buf, 0o644); err != nil {
		return fmt.Sprintf("write error: %v", err)
	}
	mode := "headless"
	if !headless {
		mode = "visible"
	}
	return fmt.Sprintf("screenshot saved to %s (%d bytes, %s CloakBrowser)", outPath, len(buf), mode)
}

// analyzeImageWithDeepSeek sends a base64-encoded image to the DeepSeek vision API.
// Builds the HTTP request manually so the JSON body is exactly what the API expects:
//
//	{"role":"user","content":[
//	  {"type":"text","text":"..."},
//	  {"type":"image_url","image_url":{"url":"data:image/png;base64,..."}}
//	]}
//
// model should be a vision-capable model (e.g. "deepseek-v4-flash").
// Set VISION_MODEL env var to override if the default model lacks vision support.
func analyzeImageWithDeepSeek(apiKey, model, base64Image, prompt string) (string, error) {
	// Detect MIME type from the base64 prefix (PNG → iVBOR, JPEG → /9j/).
	mime := "image/png"
	if strings.HasPrefix(base64Image, "/9j/") {
		mime = "image/jpeg"
	}
	dataURL := "data:" + mime + ";base64," + base64Image

	body, _ := json.Marshal(map[string]any{
		"model": model,
		"messages": []map[string]any{
			{
				"role": "user",
				"content": []map[string]any{
					{
						"type": "text",
						"text": prompt,
					},
					{
						"type": "image_url",
						"image_url": map[string]string{
							"url": dataURL,
						},
					},
				},
			},
		},
		"max_tokens": 4096,
	})

	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"https://api.deepseek.com/v1/chat/completions",
		bytes.NewReader(body),
	)
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("vision API call failed: %w", err)
	}
	defer resp.Body.Close()

	var result struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("decode response: %w", err)
	}
	if result.Error != nil {
		return "", fmt.Errorf("API error: %s", result.Error.Message)
	}
	if len(result.Choices) == 0 {
		return "", fmt.Errorf("no response from vision API (HTTP %d)", resp.StatusCode)
	}
	return result.Choices[0].Message.Content, nil
}

// fetchPageText navigates to url in a headless browser, waits for the page to
// render, then extracts the visible text via document.body.innerText.
// Falls back to a plain HTTP GET if no browser is available.
// Returns up to 10 KB of text to keep context usage reasonable.
func fetchPageText(url string) string {
	opts, err := allocOptions(true)
	if err != nil {
		// No browser — fall back to raw HTTP.
		return toolHTTPGet(url, "", "", "")
	}

	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), opts...)
	defer allocCancel()
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	var title, text string
	if err := chromedp.Run(ctx,
		chromedp.Navigate(url),
		chromedp.WaitReady("body"),
		chromedp.Sleep(1500*time.Millisecond),
		chromedp.Title(&title),
		chromedp.Evaluate(`document.body.innerText`, &text),
	); err != nil {
		// Browser failed — fall back to raw HTTP.
		return toolHTTPGet(url, "", "", "")
	}

	text = strings.TrimSpace(text)
	const maxBytes = 10_000
	if len(text) > maxBytes {
		text = text[:maxBytes] + "\n...[truncated — page has more content]"
	}
	if text == "" {
		return fmt.Sprintf("URL: %s\nTitle: %s\n\n(page rendered but no visible text extracted)", url, title)
	}
	return fmt.Sprintf("URL: %s\nTitle: %s\n\n%s", url, title, text)
}

// openInBrowser opens a URL in CloakBrowser (visible, non-headless).
// Falls back to the system default browser only if CloakBrowser is not found.
func openInBrowser(url string) error {
	// Prefer CloakBrowser — launch it directly with the URL as argument.
	if p := findCloakBrowserPath(); p != "" {
		return exec.Command(p, url).Start()
	}

	// Fallback: system default browser.
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

// findCloakBrowserPath returns the CloakBrowser executable path, or "" if not found.
// Checks CLOAK_BROWSER_PATH env var first, then common install locations.
func findCloakBrowserPath() string {
	if p := os.Getenv("CLOAK_BROWSER_PATH"); p != "" {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	candidates := []string{
		filepath.Join(os.Getenv("LOCALAPPDATA"), "CloakBrowser", "chrome.exe"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "CloakBrowser", "chrome.exe"),
		filepath.Join(os.Getenv("USERPROFILE"), "AppData", "Local", "CloakBrowser", "chrome.exe"),
	}
	for _, p := range candidates {
		if p == "" {
			continue
		}
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	for _, name := range []string{"cloak", "CloakBrowser", "cloak-browser"} {
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}

// BrowserInfo returns the detected browser name and path for display at startup.
func BrowserInfo() string {
	cloak := findCloakBrowserPath()
	if cloak != "" {
		return "CloakBrowser (" + cloak + ")"
	}
	fallback := findBrowserPath()
	if fallback == "" {
		return "no browser found — install CloakBrowser (github.com/CloakHQ/CloakBrowser) or set CLOAK_BROWSER_PATH"
	}
	return filepath.Base(fallback) + " (CloakBrowser not found — using fallback)"
}
