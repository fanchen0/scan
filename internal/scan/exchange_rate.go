package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const exchangeRateSourceXE = "xe"
const exchangeRateSourceFreeCurrencyRates = "freecurrencyrates"
const exchangeRateSourceFallback = "fallback"
const exchangeRateSourceManual = "manual"

var usdtCNYPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)1\s*USDT\s*=\s*(?:CN¥|¥|CNY|CN)?\s*([0-9]+(?:\.[0-9]+)?)\s*CNY`),
	regexp.MustCompile(`(?i)1\s+USDT\s+to\s+CNY\s+is\s+(?:CN¥|¥|CNY|CN)?\s*([0-9]+(?:\.[0-9]+)?)`),
	regexp.MustCompile(`(?i)current\s+price\s+of\s+1\s+USDT\s+to\s+CNY\s+is\s+(?:CN¥|¥|CNY|CN)?\s*([0-9]+(?:\.[0-9]+)?)`),
}

func (a *App) refreshExchangeRate(ctx context.Context) ExchangeRateStatus {
	rate, err := fetchUSDTCNYRate(ctx, a.cfg.ExchangeRateURL, a.cfg.ExchangeRateTimeout)
	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		if a.cfg.ExchangeRateFallback > 0 {
			status := ExchangeRateStatus{
				USDTCNYRate: a.cfg.ExchangeRateFallback,
				Source:      exchangeRateSourceFallback,
				Status:      "fallback",
				UpdatedAt:   time.Now(),
				LastError:   err.Error(),
			}
			a.exchangeRate = status
			return status
		}
		status := a.exchangeRate
		if status.USDTCNYRate > 0 {
			status.Status = "stale"
		} else {
			status.Status = "error"
			status.Source = exchangeRateSourceForURL(a.cfg.ExchangeRateURL)
		}
		status.LastError = err.Error()
		if status.UpdatedAt.IsZero() {
			status.UpdatedAt = time.Now()
		}
		a.exchangeRate = status
		return status
	}
	status := ExchangeRateStatus{
		USDTCNYRate: rate,
		Source:      exchangeRateSourceForURL(a.cfg.ExchangeRateURL),
		Status:      "ready",
		UpdatedAt:   time.Now(),
	}
	a.exchangeRate = status
	return status
}

func (a *App) setManualExchangeRate(rate float64) (ExchangeRateStatus, error) {
	if rate <= 0 {
		return ExchangeRateStatus{}, errors.New("invalid usdt_cny_rate")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	status := ExchangeRateStatus{
		USDTCNYRate: rate,
		Source:      exchangeRateSourceManual,
		Status:      "manual",
		UpdatedAt:   time.Now(),
	}
	a.exchangeRate = status
	return status, nil
}

func (a *App) exchangeRateStatusLocked() ExchangeRateStatus {
	status := a.exchangeRate
	if status.Status == "" {
		status.Status = "missing"
	}
	return status
}

func fetchUSDTCNYRate(ctx context.Context, url string, timeout time.Duration) (float64, error) {
	if strings.TrimSpace(url) == "" {
		return 0, errors.New("exchange rate url is empty")
	}
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	setExchangeRateHeaders(req)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("exchange rate status %d", resp.StatusCode)
	}
	if action := strings.TrimSpace(resp.Header.Get("x-amzn-waf-action")); action != "" {
		return 0, fmt.Errorf("exchange rate waf %s", action)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return 0, err
	}
	return parseUSDTCNYRate(string(body))
}

func parseUSDTCNYRate(body string) (float64, error) {
	body = strings.ReplaceAll(body, `\u00a5`, "¥")
	if rate, ok := parseJSONRate(body); ok {
		return rate, nil
	}
	for _, pattern := range usdtCNYPatterns {
		match := pattern.FindStringSubmatch(body)
		if len(match) < 2 {
			continue
		}
		value, err := strconv.ParseFloat(strings.TrimSpace(match[1]), 64)
		if err != nil || value <= 0 {
			continue
		}
		return value, nil
	}
	return 0, errors.New("usdt cny rate not found")
}

func setExchangeRateHeaders(req *http.Request) {
	req.Header.Set("accept", "application/json,text/plain,*/*")
	req.Header.Set("user-agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36 Edg/149.0.0.0")
	if isHostOrSubdomain(req.URL.Hostname(), "xe.com") {
		if auth := xeAuthHeader(); auth != "" {
			req.Header.Set("authorization", auth)
		}
		req.Header.Set("referer", "https://www.xe.com/zh-cn/currencyconverter/convert/?Amount=1&From=USD&To=CNY")
		req.Header.Set("sec-ch-ua-platform", `"macOS"`)
		req.Header.Set("sec-ch-ua", `"Microsoft Edge";v="149", "Chromium";v="149", "Not)A;Brand";v="24"`)
		req.Header.Set("sec-ch-ua-mobile", "?0")
		return
	}
	if isHostOrSubdomain(req.URL.Hostname(), "freecurrencyrates.com") {
		req.Header.Set("accept", "application/json, text/javascript, */*; q=0.01")
		req.Header.Set("accept-language", "zh-CN,zh;q=0.9,en;q=0.8,en-GB;q=0.7,en-US;q=0.6")
		req.Header.Set("referer", "https://freecurrencyrates.com/zh-hans/convert-USDT-CNY")
		req.Header.Set("sec-fetch-dest", "empty")
		req.Header.Set("sec-fetch-mode", "cors")
		req.Header.Set("sec-fetch-site", "same-origin")
		req.Header.Set("x-requested-with", "XMLHttpRequest")
		req.Header.Set("sec-ch-ua-platform", `"macOS"`)
		req.Header.Set("sec-ch-ua", `"Microsoft Edge";v="149", "Chromium";v="149", "Not)A;Brand";v="24"`)
		req.Header.Set("sec-ch-ua-mobile", "?0")
	}
}

func xeAuthHeader() string {
	if auth := strings.TrimSpace(os.Getenv("SCAN_XE_AUTH_HEADER")); auth != "" {
		return auth
	}
	return strings.TrimSpace(os.Getenv("XE_AUTH_HEADER"))
}

func isHostOrSubdomain(host, root string) bool {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	root = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(root)), ".")
	return host == root || strings.HasSuffix(host, "."+root)
}

func exchangeRateSourceForURL(rawURL string) string {
	if strings.Contains(rawURL, "freecurrencyrates.com") {
		return exchangeRateSourceFreeCurrencyRates
	}
	if strings.Contains(rawURL, "xe.com") {
		return exchangeRateSourceXE
	}
	if strings.Contains(rawURL, "binance.com") {
		return "binance"
	}
	return "remote"
}

func parseJSONRate(body string) (float64, bool) {
	var payload any
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		return 0, false
	}
	if rate, ok := findJSONRate(payload, ""); ok {
		return rate, true
	}
	return 0, false
}

func findJSONRate(value any, key string) (float64, bool) {
	switch typed := value.(type) {
	case map[string]any:
		preferred := []string{"CNY", "rate", "mid", "average", "avg", "value", "last"}
		for _, name := range preferred {
			for k, v := range typed {
				if strings.EqualFold(k, name) {
					if rate, ok := findJSONRate(v, k); ok {
						return rate, true
					}
				}
			}
		}
		for k, v := range typed {
			if rate, ok := findJSONRate(v, k); ok {
				return rate, true
			}
		}
	case []any:
		for _, item := range typed {
			if rate, ok := findJSONRate(item, key); ok {
				return rate, true
			}
		}
	case float64:
		if looksLikeUSDTCNYRate(typed, key) {
			return typed, true
		}
	}
	return 0, false
}

func looksLikeUSDTCNYRate(value float64, key string) bool {
	if value < 4 || value > 10 {
		return false
	}
	key = strings.ToLower(key)
	if key == "" {
		return true
	}
	for _, part := range []string{"cny", "rate", "mid", "average", "avg", "value", "last", "close"} {
		if strings.Contains(key, part) {
			return true
		}
	}
	return false
}

func stakeUSDTFromCNY(stakeCNY, usdtCNYRate float64) (float64, bool) {
	if stakeCNY <= 0 || usdtCNYRate <= 0 {
		return 0, false
	}
	return stakeCNY / usdtCNYRate, true
}

func stakeCNYFromUSDT(stakeUSDT, usdtCNYRate float64) (float64, bool) {
	if stakeUSDT <= 0 || usdtCNYRate <= 0 {
		return 0, false
	}
	return stakeUSDT * usdtCNYRate, true
}
