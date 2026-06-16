package scan

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestParseUSDTCNYRateFromBinanceText(t *testing.T) {
	rate, err := parseUSDTCNYRate(`As of Jun 14, 2026, the current price of 1 USDT to CNY is CN¥6.76.`)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(rate-6.76) > 0.0001 {
		t.Fatalf("rate=%v want 6.76", rate)
	}
}

func TestParseUSDTCNYRateFromXEJSON(t *testing.T) {
	rate, err := parseUSDTCNYRate(`{"statistics":{"rate":7.1234}}`)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(rate-7.1234) > 0.0001 {
		t.Fatalf("rate=%v want 7.1234", rate)
	}
}

func TestParseUSDTCNYRateFromFreeCurrencyRatesJSON(t *testing.T) {
	rate, err := parseUSDTCNYRate(`{"updated":"1781455126","USDT":1.0007295770438749,"CNY":6.770325218368182}`)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(rate-6.770325218368182) > 0.0001 {
		t.Fatalf("rate=%v want 6.770325218368182", rate)
	}
}

func TestSetExchangeRateHeadersForFreeCurrencyRates(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "https://freecurrencyrates.com/api/action.php?s=fcr&iso=USDT-CNY", nil)
	if err != nil {
		t.Fatal(err)
	}
	setExchangeRateHeaders(req)
	if got := req.Header.Get("x-requested-with"); got != "XMLHttpRequest" {
		t.Fatalf("x-requested-with=%q", got)
	}
	if got := req.Header.Get("referer"); got != "https://freecurrencyrates.com/zh-hans/convert-USDT-CNY" {
		t.Fatalf("referer=%q", got)
	}
}

func TestSetExchangeRateHeadersForXEUsesEnvAuthOnly(t *testing.T) {
	t.Setenv("SCAN_XE_AUTH_HEADER", "")
	t.Setenv("XE_AUTH_HEADER", "")
	req, err := http.NewRequest(http.MethodGet, "https://www.xe.com/api/protected/statistics/?from=USD&to=CNY", nil)
	if err != nil {
		t.Fatal(err)
	}
	setExchangeRateHeaders(req)
	if got := req.Header.Get("authorization"); got != "" {
		t.Fatalf("authorization=%q want empty when env is unset", got)
	}

	t.Setenv("XE_AUTH_HEADER", "Basic test-token")
	req, err = http.NewRequest(http.MethodGet, "https://www.xe.com/api/protected/statistics/?from=USD&to=CNY", nil)
	if err != nil {
		t.Fatal(err)
	}
	setExchangeRateHeaders(req)
	if got := req.Header.Get("authorization"); got != "Basic test-token" {
		t.Fatalf("authorization=%q want env value", got)
	}

	req, err = http.NewRequest(http.MethodGet, "https://xe.com.evil.example/api/protected/statistics/?from=USD&to=CNY", nil)
	if err != nil {
		t.Fatal(err)
	}
	setExchangeRateHeaders(req)
	if got := req.Header.Get("authorization"); got != "" {
		t.Fatalf("authorization leaked to lookalike host: %q", got)
	}
}

func TestParseUSDTCNYRateNotFound(t *testing.T) {
	if _, err := parseUSDTCNYRate(`challenge required`); err == nil {
		t.Fatal("expected parse failure")
	}
}

func TestRefreshExchangeRateFallsBackOnChallenge(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("x-amzn-waf-action", "challenge")
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	app := &App{cfg: Config{
		ExchangeRateURL:      server.URL,
		ExchangeRateTimeout:  time.Second,
		ExchangeRateFallback: 6.76,
	}}
	status := app.refreshExchangeRate(context.Background())
	if status.Status != "fallback" || status.Source != exchangeRateSourceFallback {
		t.Fatalf("status=%+v want fallback", status)
	}
	if math.Abs(status.USDTCNYRate-6.76) > 0.0001 {
		t.Fatalf("rate=%v want 6.76", status.USDTCNYRate)
	}
	if status.LastError == "" {
		t.Fatalf("expected fallback to keep last error")
	}
}

func TestStakeUSDTConversion(t *testing.T) {
	usdt, ok := stakeUSDTFromCNY(676, 6.76)
	if !ok || math.Abs(usdt-100) > 0.0001 {
		t.Fatalf("usdt=%v ok=%v", usdt, ok)
	}
	cny, ok := stakeCNYFromUSDT(300, 6.76)
	if !ok || math.Abs(cny-2028) > 0.0001 {
		t.Fatalf("cny=%v ok=%v", cny, ok)
	}
	if _, ok := stakeUSDTFromCNY(100, 0); ok {
		t.Fatal("zero rate should fail")
	}
}
