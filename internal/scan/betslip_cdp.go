package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const chromeCDPRequestTimeout = 12 * time.Second
const chromeCDPStatusTimeout = 1500 * time.Millisecond

type chromeCDPTarget struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

type chromeCDPClient struct {
	conn   *websocket.Conn
	mu     sync.Mutex
	nextID int64
	target string
}

type chromeCDPVersion struct {
	Browser         string `json:"Browser"`
	ProtocolVersion string `json:"Protocol-Version"`
	UserAgent       string `json:"User-Agent"`
}

type chromeCDPResponse struct {
	ID     int64           `json:"id,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func runStakeBetSlipChromeCDP(ctx context.Context, cdpURL, matchURL string, target StakeBetSlipTarget) (string, error) {
	timeoutCtx, cancel := context.WithTimeout(ctx, stakeBetSlipTimeout)
	defer cancel()

	readyJS, err := stakeReadyJavaScript(target)
	if err != nil {
		return "", err
	}
	languageJS, err := stakeForceEnglishJavaScript()
	if err != nil {
		return "", err
	}
	exactJS, err := stakeExactSessionBetJavaScript(target)
	if err != nil {
		return "", err
	}
	clickJS, err := stakeClickJavaScript(target)
	if err != nil {
		return "", err
	}
	verifyJS, err := stakeVerifyJavaScript(target)
	if err != nil {
		return "", err
	}
	fillJS, err := stakeFillAmountJavaScript(target)
	if err != nil {
		return "", err
	}

	cdp, err := openChromeCDPTab(timeoutCtx, cdpURL)
	if err != nil {
		return "", err
	}
	defer cdp.close()

	if _, err := cdp.call(timeoutCtx, "Page.enable", nil); err != nil {
		return "", err
	}
	if _, err := cdp.call(timeoutCtx, "Runtime.enable", nil); err != nil {
		return "", err
	}
	if _, err := cdp.call(timeoutCtx, "Page.bringToFront", nil); err != nil {
		return "", err
	}
	if err := cdp.navigate(timeoutCtx, matchURL); err != nil {
		return "", err
	}
	if err := cdp.waitFor(timeoutCtx, `String(document.readyState === "complete" || document.readyState === "interactive")`, "true", 80, 250*time.Millisecond); err != nil {
		return "", err
	}
	if err := cdp.waitFor(timeoutCtx, `String(document.querySelectorAll("button").length > 0)`, "true", 80, 400*time.Millisecond); err != nil {
		return "", err
	}

	languageResult, _ := cdp.evaluate(timeoutCtx, languageJS)
	if strings.Contains(languageResult, `"clicked":true`) {
		time.Sleep(2 * time.Second)
		_ = cdp.waitFor(timeoutCtx, `String(document.readyState === "complete" || document.readyState === "interactive")`, "true", 80, 250*time.Millisecond)
		_ = cdp.waitFor(timeoutCtx, `String(document.querySelectorAll("button").length > 0)`, "true", 80, 400*time.Millisecond)
	}
	currentURL, _ := cdp.evaluate(timeoutCtx, `location.href`)
	if strings.Contains(currentURL, "/zh/sports/") {
		if err := cdp.navigate(timeoutCtx, matchURL); err != nil {
			return "", err
		}
		_ = cdp.waitFor(timeoutCtx, `String(document.readyState === "complete" || document.readyState === "interactive")`, "true", 80, 250*time.Millisecond)
		_ = cdp.waitFor(timeoutCtx, `String(document.querySelectorAll("button").length > 0)`, "true", 80, 400*time.Millisecond)
		languageResult = `{"ok":true,"forced":"en","clicked":true,"reloaded_url":` + jsonString(matchURL) + `}`
	}
	if strings.TrimSpace(languageResult) == "" {
		languageResult = `{"ok":false,"error":"not_attempted"}`
	}

	if err := cdp.waitFor(timeoutCtx, readyJS, "true", 60, 500*time.Millisecond); err != nil {
		return "", err
	}

	clickResult := `{"ok":false,"error":"not_attempted"}`
	verifyResult := `{"ok":false,"slip_text":""}`
	exactResult, err := cdp.evaluate(timeoutCtx, exactJS)
	if err != nil {
		return "", err
	}
	clickResult = exactResult
	if jsonResultOK(exactResult) {
		if err := cdp.navigate(timeoutCtx, matchURL); err != nil {
			return "", err
		}
		_ = cdp.waitFor(timeoutCtx, `String(document.readyState === "complete" || document.readyState === "interactive")`, "true", 80, 250*time.Millisecond)
		_ = cdp.waitFor(timeoutCtx, `String(document.querySelectorAll("button").length > 0 || document.querySelectorAll("input").length > 0)`, "true", 80, 400*time.Millisecond)
		_ = cdp.waitFor(timeoutCtx, readyJS, "true", 60, 500*time.Millisecond)
		for i := 0; i < 30; i++ {
			verifyResult, err = cdp.evaluate(timeoutCtx, verifyJS)
			if err != nil {
				return "", err
			}
			if jsonResultOK(verifyResult) {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
	if !jsonResultOK(verifyResult) {
		for i := 0; i < 45; i++ {
			clickResult, err = cdp.evaluate(timeoutCtx, clickJS)
			if err != nil {
				return "", err
			}
			if stakeScopeTabSwitched(clickResult) {
				_, _ = cdp.dispatchClickFromJSON(timeoutCtx, clickResult, "scope_tab")
				time.Sleep(700 * time.Millisecond)
				continue
			}
			if jsonResultOK(clickResult) {
				time.Sleep(700 * time.Millisecond)
				verifyResult, err = cdp.evaluate(timeoutCtx, verifyJS)
				if err != nil {
					return "", err
				}
				if jsonResultOK(verifyResult) {
					break
				}
				if clicked, _ := cdp.dispatchClickFromJSON(timeoutCtx, clickResult, ""); clicked {
					time.Sleep(700 * time.Millisecond)
					verifyResult, err = cdp.evaluate(timeoutCtx, verifyJS)
					if err != nil {
						return "", err
					}
					if jsonResultOK(verifyResult) {
						break
					}
				}
			}
			time.Sleep(500 * time.Millisecond)
		}
		if !jsonResultOK(verifyResult) {
			for i := 0; i < 30; i++ {
				verifyResult, err = cdp.evaluate(timeoutCtx, verifyJS)
				if err != nil {
					return "", err
				}
				if jsonResultOK(verifyResult) {
					break
				}
				time.Sleep(500 * time.Millisecond)
			}
		}
	}

	fillResult := `{"ok":true,"skipped":true}`
	for i := 0; i < 30; i++ {
		fillResult, err = cdp.evaluate(timeoutCtx, fillJS)
		if err != nil {
			return "", err
		}
		if jsonResultOK(fillResult) {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	return `{"language":` + normalizeJSONObject(languageResult, "language") + `,"click":` + normalizeJSONObject(clickResult, "click") + `,"verify":` + normalizeJSONObject(verifyResult, "verify") + `,"fill":` + normalizeJSONObject(fillResult, "fill") + `}`, nil
}

func runRaybetBetSlipChromeCDP(ctx context.Context, cdpURL, matchURL string, target RaybetBetSlipTarget) (string, error) {
	timeoutCtx, cancel := context.WithTimeout(ctx, raybetBetSlipTimeout)
	defer cancel()

	clickJS, err := raybetClickJavaScript(target)
	if err != nil {
		return "", err
	}
	verifyJS, err := raybetVerifyJavaScript(target)
	if err != nil {
		return "", err
	}
	fillJS, err := raybetFillAmountJavaScript(target)
	if err != nil {
		return "", err
	}

	cdp, err := openChromeCDPTab(timeoutCtx, cdpURL)
	if err != nil {
		return "", err
	}
	defer cdp.close()

	if _, err := cdp.call(timeoutCtx, "Page.enable", nil); err != nil {
		return "", err
	}
	if _, err := cdp.call(timeoutCtx, "Runtime.enable", nil); err != nil {
		return "", err
	}
	if _, err := cdp.call(timeoutCtx, "Page.bringToFront", nil); err != nil {
		return "", err
	}
	if err := cdp.navigate(timeoutCtx, matchURL); err != nil {
		return "", err
	}
	if err := cdp.waitFor(timeoutCtx, `String(document.readyState === "complete" || document.readyState === "interactive")`, "true", 60, 250*time.Millisecond); err != nil {
		return "", err
	}
	readyJS, err := raybetReadyJavaScript(target)
	if err != nil {
		return "", err
	}
	if err := cdp.waitFor(timeoutCtx, readyJS, "true", 80, 400*time.Millisecond); err != nil {
		return "", err
	}

	clickResult, err := cdp.evaluate(timeoutCtx, clickJS)
	if err != nil {
		return "", err
	}
	time.Sleep(time.Second)
	verifyResult, err := cdp.evaluate(timeoutCtx, verifyJS)
	if err != nil {
		return "", err
	}
	if !jsonResultOK(verifyResult) {
		if clicked, _ := cdp.dispatchClickFromJSON(timeoutCtx, clickResult, ""); clicked {
			time.Sleep(time.Second)
			verifyResult, err = cdp.evaluate(timeoutCtx, verifyJS)
			if err != nil {
				return "", err
			}
		}
	}
	fillResult, err := cdp.evaluate(timeoutCtx, fillJS)
	if err != nil {
		return "", err
	}
	return `{"click":` + normalizeJSONObject(clickResult, "click") + `,"verify":` + normalizeJSONObject(verifyResult, "verify") + `,"fill":` + normalizeJSONObject(fillResult, "fill") + `}`, nil
}

func openChromeCDPTab(ctx context.Context, cdpURL string) (*chromeCDPClient, error) {
	target, err := createChromeCDPTarget(ctx, cdpURL)
	if err != nil {
		return nil, err
	}
	if target.WebSocketDebuggerURL == "" {
		return nil, errors.New("chrome cdp target missing websocket debugger url")
	}
	dialer := websocket.Dialer{HandshakeTimeout: chromeCDPRequestTimeout}
	conn, _, err := dialer.DialContext(ctx, target.WebSocketDebuggerURL, nil)
	if err != nil {
		return nil, fmt.Errorf("connect chrome cdp websocket: %w", err)
	}
	return &chromeCDPClient{conn: conn, target: target.ID}, nil
}

func (a *App) ChromeCDPStatus(ctx context.Context, full bool, testURL string) ChromeCDPStatus {
	if strings.TrimSpace(testURL) == "" && full {
		testURL = a.raybetOrigin()
	}
	return checkChromeCDP(ctx, a.cfg.ChromeCDPURL, a.cfg.BetSlipDriver, testURL, full)
}

func (a *App) StartChromeCDP(ctx context.Context) (ChromeCDPStartResult, ChromeCDPStatus) {
	initial := a.ChromeCDPStatus(ctx, false, "")
	result := ChromeCDPStartResult{
		Status:    "starting",
		URL:       strings.TrimSpace(a.cfg.ChromeCDPURL),
		StartedAt: time.Now(),
	}
	if initial.OK {
		result.OK = true
		result.Status = "already_running"
		result.Message = "Chrome CDP 已在运行"
		return result, initial
	}
	if normalizeBetSlipDriver(a.cfg.BetSlipDriver) != betSlipDriverCDP {
		result.Status = "disabled"
		result.LastError = "SCAN_BETSLIP_DRIVER is not cdp"
		return result, initial
	}
	if runtime.GOOS != "darwin" {
		result.Status = "unsupported_os"
		result.LastError = "当前自动启动 Chrome CDP 只支持 macOS；请手动用 --remote-debugging-port 启动"
		return result, initial
	}

	command, profileDir, err := chromeCDPStartCommand(a.cfg.ChromeCDPURL)
	result.Command = command
	result.ProfileDir = profileDir
	if err != nil {
		result.Status = "error"
		result.LastError = err.Error()
		return result, initial
	}
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		result.Status = "error"
		result.LastError = fmt.Sprintf("create chrome profile dir: %v", err)
		return result, initial
	}
	if len(command) == 0 {
		result.Status = "error"
		result.LastError = "chrome cdp command is empty"
		return result, initial
	}
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	if output, err := cmd.CombinedOutput(); err != nil {
		result.Status = "error"
		detail := strings.TrimSpace(string(output))
		if detail != "" {
			result.LastError = fmt.Sprintf("%v: %s", err, detail)
		} else {
			result.LastError = err.Error()
		}
		return result, initial
	}

	var status ChromeCDPStatus
	for i := 0; i < 10; i++ {
		time.Sleep(500 * time.Millisecond)
		status = a.ChromeCDPStatus(ctx, i == 9, "")
		if status.OK {
			result.OK = true
			result.Status = "started"
			result.Message = "Chrome CDP 已启动"
			return result, status
		}
	}
	result.Status = "launched_but_unready"
	result.LastError = firstNonEmpty(status.LastError, "Chrome 已启动，但 CDP 端口暂未就绪")
	return result, status
}

func chromeCDPStartCommand(rawURL string) ([]string, string, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, "", fmt.Errorf("parse chrome cdp url: %w", err)
	}
	host := parsed.Hostname()
	if host == "" {
		return nil, "", errors.New("chrome cdp url missing host")
	}
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return nil, "", fmt.Errorf("refuse to start local Chrome for non-local cdp host %q", host)
	}
	port := parsed.Port()
	if port == "" {
		if parsed.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	profileDir := filepath.Join(os.TempDir(), "scan-chrome-cdp-"+port)
	if port == "9222" {
		profileDir = filepath.Join(os.TempDir(), "scan-chrome-cdp")
	}
	command := []string{
		"open",
		"-na",
		"Google Chrome",
		"--args",
		"--remote-debugging-address=127.0.0.1",
		"--remote-debugging-port=" + port,
		"--user-data-dir=" + profileDir,
		"--no-first-run",
		"--no-default-browser-check",
	}
	return command, profileDir, nil
}

func checkChromeCDP(ctx context.Context, cdpURL, driver, testURL string, full bool) ChromeCDPStatus {
	status := ChromeCDPStatus{
		Status:    "checking",
		Driver:    normalizeBetSlipDriver(driver),
		URL:       strings.TrimRight(strings.TrimSpace(cdpURL), "/"),
		TestURL:   strings.TrimSpace(testURL),
		CheckedAt: time.Now(),
	}
	if status.Driver != betSlipDriverCDP {
		status.Status = "disabled"
		status.LastError = "SCAN_BETSLIP_DRIVER is not cdp"
		return status
	}
	if status.URL == "" {
		status.Status = "missing_url"
		status.LastError = "SCAN_CHROME_CDP_URL is empty"
		return status
	}

	versionCtx := ctx
	cancel := func() {}
	if _, ok := ctx.Deadline(); !ok {
		versionCtx, cancel = context.WithTimeout(ctx, chromeCDPStatusTimeout)
	}
	version, err := chromeCDPVersionRequest(versionCtx, status.URL)
	cancel()
	if err != nil {
		status.Status = "unreachable"
		status.LastError = err.Error()
		return status
	}
	status.Browser = version.Browser
	status.ProtocolVersion = version.ProtocolVersion
	status.UserAgent = version.UserAgent
	if !full {
		status.OK = true
		status.Status = "reachable"
		return status
	}

	fullCtx, fullCancel := context.WithTimeout(ctx, 15*time.Second)
	defer fullCancel()
	cdp, err := openChromeCDPTab(fullCtx, status.URL)
	if err != nil {
		status.Status = "target_error"
		status.LastError = err.Error()
		return status
	}
	status.TargetCreated = true
	status.WebSocketOK = true
	defer func() {
		cdp.close()
		_ = closeChromeCDPTarget(status.URL, cdp.target)
	}()

	if _, err := cdp.call(fullCtx, "Page.enable", nil); err != nil {
		status.Status = "page_error"
		status.LastError = err.Error()
		return status
	}
	if _, err := cdp.call(fullCtx, "Runtime.enable", nil); err != nil {
		status.Status = "runtime_error"
		status.LastError = err.Error()
		return status
	}
	if strings.TrimSpace(status.TestURL) == "" {
		status.TestURL = "about:blank"
	}
	if err := cdp.navigate(fullCtx, status.TestURL); err != nil {
		status.Status = "navigation_error"
		status.LastError = err.Error()
		return status
	}
	if err := cdp.waitFor(fullCtx, `String(document.readyState === "complete" || document.readyState === "interactive")`, "true", 40, 250*time.Millisecond); err != nil {
		status.Status = "navigation_timeout"
		status.LastError = err.Error()
		return status
	}
	current, err := cdp.evaluate(fullCtx, `location.href`)
	if err != nil {
		status.Status = "evaluate_error"
		status.LastError = err.Error()
		return status
	}
	status.CurrentURL = current
	status.NavigationOK = true
	status.OK = true
	status.Status = "ready"
	return status
}

func chromeCDPVersionRequest(ctx context.Context, cdpURL string) (chromeCDPVersion, error) {
	base := strings.TrimRight(strings.TrimSpace(cdpURL), "/")
	if base == "" {
		return chromeCDPVersion{}, errors.New("chrome cdp url is empty")
	}
	client := http.Client{Timeout: chromeCDPStatusTimeout}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/json/version", nil)
	if err != nil {
		return chromeCDPVersion{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return chromeCDPVersion{}, fmt.Errorf("GET %s/json/version: %w", base, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return chromeCDPVersion{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return chromeCDPVersion{}, fmt.Errorf("GET %s/json/version returned %s: %s", base, resp.Status, strings.TrimSpace(string(body)))
	}
	var version chromeCDPVersion
	if err := json.Unmarshal(body, &version); err != nil {
		return chromeCDPVersion{}, err
	}
	if strings.TrimSpace(version.Browser) == "" {
		return chromeCDPVersion{}, errors.New("chrome cdp version response missing Browser")
	}
	return version, nil
}

func closeChromeCDPTarget(cdpURL, targetID string) error {
	base := strings.TrimRight(strings.TrimSpace(cdpURL), "/")
	targetID = strings.TrimSpace(targetID)
	if base == "" || targetID == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), chromeCDPStatusTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/json/close/"+targetID, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: chromeCDPStatusTimeout}).Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<10))
	return resp.Body.Close()
}

func createChromeCDPTarget(ctx context.Context, cdpURL string) (chromeCDPTarget, error) {
	base := strings.TrimRight(strings.TrimSpace(cdpURL), "/")
	if base == "" {
		return chromeCDPTarget{}, errors.New("chrome cdp url is empty")
	}
	endpoint := base + "/json/new?about:blank"
	client := http.Client{Timeout: chromeCDPRequestTimeout}
	methods := []string{http.MethodPut, http.MethodGet, http.MethodPost}
	var lastErr error
	for _, method := range methods {
		req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
		if err != nil {
			return chromeCDPTarget{}, err
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			lastErr = fmt.Errorf("%s %s returned %s: %s", method, endpoint, resp.Status, strings.TrimSpace(string(body)))
			continue
		}
		var target chromeCDPTarget
		if err := json.Unmarshal(body, &target); err != nil {
			lastErr = err
			continue
		}
		return target, nil
	}
	if lastErr == nil {
		lastErr = errors.New("chrome cdp target creation failed")
	}
	return chromeCDPTarget{}, fmt.Errorf("chrome cdp unavailable at %s: %w", base, lastErr)
}

func (c *chromeCDPClient) close() {
	_ = c.conn.Close()
}

func (c *chromeCDPClient) navigate(ctx context.Context, rawURL string) error {
	if strings.TrimSpace(rawURL) == "" {
		return errors.New("navigation url is empty")
	}
	_, err := c.call(ctx, "Page.navigate", map[string]any{"url": rawURL})
	return err
}

func (c *chromeCDPClient) dispatchClickFromJSON(ctx context.Context, raw, path string) (bool, error) {
	x, y, ok := cdpClickPointFromJSON(raw, path)
	if !ok {
		return false, nil
	}
	if _, err := c.call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseMoved",
		"x":    x,
		"y":    y,
	}); err != nil {
		return false, err
	}
	if _, err := c.call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type":       "mousePressed",
		"x":          x,
		"y":          y,
		"button":     "left",
		"buttons":    1,
		"clickCount": 1,
	}); err != nil {
		return false, err
	}
	if _, err := c.call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type":       "mouseReleased",
		"x":          x,
		"y":          y,
		"button":     "left",
		"buttons":    0,
		"clickCount": 1,
	}); err != nil {
		return false, err
	}
	return true, nil
}

func (c *chromeCDPClient) waitFor(ctx context.Context, expression, want string, attempts int, delay time.Duration) error {
	var last string
	for i := 0; i < attempts; i++ {
		value, err := c.evaluate(ctx, expression)
		if err == nil {
			last = strings.TrimSpace(value)
			if last == want {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
	return fmt.Errorf("chrome cdp wait timed out: want %q got %q", want, last)
}

func (c *chromeCDPClient) evaluate(ctx context.Context, expression string) (string, error) {
	raw, err := c.call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    expression,
		"returnByValue": true,
		"awaitPromise":  true,
		"userGesture":   true,
	})
	if err != nil {
		return "", err
	}
	var payload struct {
		Result struct {
			Value       json.RawMessage `json:"value"`
			Description string          `json:"description"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails,omitempty"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", err
	}
	if payload.ExceptionDetails != nil {
		detail := payload.ExceptionDetails.Exception.Description
		if detail == "" {
			detail = payload.ExceptionDetails.Text
		}
		return "", fmt.Errorf("chrome cdp javascript exception: %s", detail)
	}
	if len(payload.Result.Value) == 0 || bytes.Equal(payload.Result.Value, []byte("null")) {
		return payload.Result.Description, nil
	}
	var s string
	if err := json.Unmarshal(payload.Result.Value, &s); err == nil {
		return s, nil
	}
	return strings.TrimSpace(string(payload.Result.Value)), nil
}

func (c *chromeCDPClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.nextID++
	id := c.nextID
	request := map[string]any{
		"id":     id,
		"method": method,
	}
	if params != nil {
		request["params"] = params
	}
	deadline := time.Now().Add(chromeCDPRequestTimeout)
	_ = c.conn.SetWriteDeadline(deadline)
	if err := c.conn.WriteJSON(request); err != nil {
		return nil, fmt.Errorf("chrome cdp write %s: %w", method, err)
	}
	for {
		_ = c.conn.SetReadDeadline(time.Now().Add(chromeCDPRequestTimeout))
		var response chromeCDPResponse
		if err := c.conn.ReadJSON(&response); err != nil {
			return nil, fmt.Errorf("chrome cdp read %s: %w", method, err)
		}
		if response.ID != id {
			continue
		}
		if response.Error != nil {
			return nil, fmt.Errorf("chrome cdp %s failed: %s", method, response.Error.Message)
		}
		return response.Result, nil
	}
}

func jsonResultOK(raw string) bool {
	var payload struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return strings.Contains(raw, `"ok":true`)
	}
	return payload.OK
}

func stakeScopeTabSwitched(raw string) bool {
	var payload struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return false
	}
	return payload.Error == "scope_tab_switched"
}

func cdpClickPointFromJSON(raw, path string) (float64, float64, bool) {
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return 0, 0, false
	}
	var node any = payload
	if path != "" {
		current, ok := payload[path]
		if !ok {
			return 0, 0, false
		}
		node = current
	}
	values, ok := node.(map[string]any)
	if !ok {
		return 0, 0, false
	}
	x, xOK := numberFromMap(values, "viewport_x")
	y, yOK := numberFromMap(values, "viewport_y")
	if !xOK || !yOK || x < 0 || y < 0 {
		return 0, 0, false
	}
	return x, y, true
}

func numberFromMap(values map[string]any, key string) (float64, bool) {
	switch value := values[key].(type) {
	case float64:
		return value, true
	case int:
		return float64(value), true
	case json.Number:
		parsed, err := value.Float64()
		return parsed, err == nil
	default:
		return 0, false
	}
}

func normalizeJSONObject(raw, label string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return `{"ok":false,"error":"empty_` + label + `"}`
	}
	var payload any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return `{"ok":false,"error":"invalid_` + label + `","raw":` + jsonString(raw) + `}`
	}
	return raw
}

func jsonString(value string) string {
	body, _ := json.Marshal(value)
	return string(body)
}
