package scan

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

//go:embed web/*
var embeddedWeb embed.FS

const alertSoundFilename = "_.mp3"
const scanCommandHeader = "X-Scan-Command"
const scanCommandHeaderValue = "1"

const (
	collectCommandCooldown = 30 * time.Second
	rebuildCommandCooldown = 10 * time.Second
	betSlipCommandCooldown = 2 * time.Second
)

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/status", a.handleStatus)
	mux.HandleFunc("/api/assets/reload", a.handleReloadAssets)
	mux.HandleFunc("/api/collect", a.handleCollect)
	mux.HandleFunc("/api/scan/rebuild", a.handleRebuild)
	mux.HandleFunc("/api/scan/start", a.handleScanStart)
	mux.HandleFunc("/api/scan/stop", a.handleScanStop)
	mux.HandleFunc("/api/scan/runtime", a.handleScanRuntime)
	mux.HandleFunc("/api/scan/logs", a.handleScanLogs)
	mux.HandleFunc("/api/matches", a.handleMatches)
	mux.HandleFunc("/api/watchlist", a.handleWatchlist)
	mux.HandleFunc("/api/opportunities", a.handleOpportunities)
	mux.HandleFunc("/api/exchange-rate/manual", a.handleExchangeRateManual)
	mux.HandleFunc("/api/exchange-rate/refresh", a.handleExchangeRateRefresh)
	mux.HandleFunc("/api/betslip/cdp/start", a.handleBetSlipCDPStart)
	mux.HandleFunc("/api/betslip/cdp/check", a.handleBetSlipCDPCheck)
	mux.HandleFunc("/api/betslip/raybet/open", a.handleRaybetBetSlipOpen)
	mux.HandleFunc("/api/betslip/stake/open", a.handleStakeBetSlipOpen)
	mux.HandleFunc("/api/coverage", a.handleCoverage)
	mux.HandleFunc("/api/odds-updates", a.handleOddsUpdates)
	mux.HandleFunc("/api/events", func(w http.ResponseWriter, r *http.Request) { writeSSE(w, r, a.events) })
	mux.HandleFunc("/alert.mp3", a.handleAlertSound)
	mux.HandleFunc("/", a.handleStatic)
	return withCORS(mux)
}

func (a *App) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, a.Status(), http.StatusOK)
}

func (a *App) handleReloadAssets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, map[string]string{"error": "method not allowed"}, http.StatusMethodNotAllowed)
		return
	}
	if !requireScanCommand(w, r) {
		return
	}
	if err := a.ReloadAssets(); err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "status": a.Status()}, http.StatusOK)
}

func (a *App) handleCollect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, map[string]string{"error": "method not allowed"}, http.StatusMethodNotAllowed)
		return
	}
	if !requireScanCommand(w, r) {
		return
	}
	if !a.requireCommandCooldown(w, "collect", collectCommandCooldown) {
		return
	}
	if err := a.Collect(r.Context()); err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "status": a.Status()}, http.StatusOK)
}

func (a *App) handleRebuild(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, map[string]string{"error": "method not allowed"}, http.StatusMethodNotAllowed)
		return
	}
	if !requireScanCommand(w, r) {
		return
	}
	if !a.requireCommandCooldown(w, "scan_rebuild", rebuildCommandCooldown) {
		return
	}
	if err := a.RebuildScan(r.Context()); err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "status": a.Status()}, http.StatusOK)
}

func (a *App) handleScanStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, map[string]string{"error": "method not allowed"}, http.StatusMethodNotAllowed)
		return
	}
	if !requireScanCommand(w, r) {
		return
	}
	var body struct {
		IntervalSeconds int `json:"interval_seconds"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.IntervalSeconds <= 0 {
		body.IntervalSeconds = defaultScanIntervalSeconds
	}
	if err := a.StartScan(body.IntervalSeconds); err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "scan_runtime": a.ScanRuntime(), "status": a.Status()}, http.StatusOK)
}

func (a *App) handleScanStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, map[string]string{"error": "method not allowed"}, http.StatusMethodNotAllowed)
		return
	}
	if !requireScanCommand(w, r) {
		return
	}
	a.StopScan()
	writeJSON(w, map[string]any{"ok": true, "scan_runtime": a.ScanRuntime(), "status": a.Status()}, http.StatusOK)
}

func (a *App) handleScanRuntime(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"scan_runtime": a.ScanRuntime()}, http.StatusOK)
}

func (a *App) handleScanLogs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	writeJSON(w, map[string]any{"logs": a.ScanLogs(limit)}, http.StatusOK)
}

func (a *App) handleMatches(w http.ResponseWriter, r *http.Request) {
	items, err := a.store.MatchedEvents()
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusInternalServerError)
		return
	}
	if items == nil {
		items = []MatchedEvent{}
	}
	writeJSON(w, map[string]any{"matches": items}, http.StatusOK)
}

func (a *App) handleWatchlist(w http.ResponseWriter, r *http.Request) {
	items, err := a.store.Watchlist()
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusInternalServerError)
		return
	}
	live, err := a.store.LiveMarkets()
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusInternalServerError)
		return
	}
	items = ApplyLiveMarkets(items, live)
	if items == nil {
		items = []WatchItem{}
	}
	writeJSON(w, map[string]any{"watchlist": items}, http.StatusOK)
}

func (a *App) handleOpportunities(w http.ResponseWriter, r *http.Request) {
	minEdgePct, hasMinEdge, err := parseOptionalFloatParam(r, "min_edge_pct")
	if err != nil {
		writeJSON(w, map[string]string{"error": "invalid min_edge_pct"}, http.StatusBadRequest)
		return
	}
	sizing, err := a.parseStakeSizing(r)
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusBadRequest)
		return
	}
	if !a.isScanRunning() {
		response := map[string]any{
			"opportunities": []Opportunity{},
			"scan_running":  false,
			"sizing_mode":   sizing.Mode,
			"sizing_amount": sizing.Amount,
		}
		if hasMinEdge {
			response["min_edge_pct"] = minEdgePct
		}
		writeJSON(w, response, http.StatusOK)
		return
	}
	if hasMinEdge || hasStakeSizingQuery(r) {
		if !hasMinEdge {
			minEdgePct = a.cfg.MinEdgePct
		}
		watch, err := a.store.Watchlist()
		if err != nil {
			writeJSON(w, map[string]string{"error": err.Error()}, http.StatusInternalServerError)
			return
		}
		live, err := a.store.LiveMarkets()
		if err != nil {
			writeJSON(w, map[string]string{"error": err.Error()}, http.StatusInternalServerError)
			return
		}
		items := CalculateOpportunityCandidatesWithSizing(ApplyLiveMarkets(watch, live), sizing, minEdgePct)
		items, err = a.store.ApplyOpportunityFirstSeen(items)
		if err != nil {
			writeJSON(w, map[string]string{"error": err.Error()}, http.StatusInternalServerError)
			return
		}
		if items == nil {
			items = []Opportunity{}
		}
		writeJSON(w, map[string]any{
			"opportunities": items,
			"min_edge_pct":  minEdgePct,
			"scan_running":  true,
			"sizing_mode":   sizing.Mode,
			"sizing_amount": sizing.Amount,
		}, http.StatusOK)
		return
	}
	items, err := a.store.Opportunities()
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusInternalServerError)
		return
	}
	if items == nil {
		items = []Opportunity{}
	}
	writeJSON(w, map[string]any{
		"opportunities": items,
		"scan_running":  true,
		"sizing_mode":   sizing.Mode,
		"sizing_amount": sizing.Amount,
	}, http.StatusOK)
}

func (a *App) handleExchangeRateManual(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, map[string]string{"error": "method not allowed"}, http.StatusMethodNotAllowed)
		return
	}
	if !requireScanCommand(w, r) {
		return
	}
	var body struct {
		USDTCNYRate float64 `json:"usdt_cny_rate"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, map[string]string{"error": "invalid json"}, http.StatusBadRequest)
		return
	}
	status, err := a.setManualExchangeRate(body.USDTCNYRate)
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "exchange_rate": status, "status": a.Status()}, http.StatusOK)
}

func (a *App) handleExchangeRateRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, map[string]string{"error": "method not allowed"}, http.StatusMethodNotAllowed)
		return
	}
	if !requireScanCommand(w, r) {
		return
	}
	status := a.refreshExchangeRate(r.Context())
	writeJSON(w, map[string]any{
		"ok":            status.USDTCNYRate > 0 && status.LastError == "",
		"exchange_rate": status,
		"status":        a.Status(),
	}, http.StatusOK)
}

func (a *App) handleBetSlipCDPCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, map[string]string{"error": "method not allowed"}, http.StatusMethodNotAllowed)
		return
	}
	if !requireScanCommand(w, r) {
		return
	}
	var body struct {
		TestURL string `json:"test_url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	testURL := strings.TrimSpace(body.TestURL)
	if testURL == "" {
		testURL = strings.TrimSpace(r.URL.Query().Get("test_url"))
	}
	status := a.ChromeCDPStatus(r.Context(), true, testURL)
	writeJSON(w, map[string]any{
		"ok":         status.OK,
		"chrome_cdp": status,
		"status":     a.Status(),
	}, http.StatusOK)
}

func (a *App) handleBetSlipCDPStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, map[string]string{"error": "method not allowed"}, http.StatusMethodNotAllowed)
		return
	}
	if !requireScanCommand(w, r) {
		return
	}
	if !a.requireCommandCooldown(w, "betslip_cdp_start", betSlipCommandCooldown) {
		return
	}
	result, cdpStatus := a.StartChromeCDP(r.Context())
	writeJSON(w, map[string]any{
		"ok":         result.OK && cdpStatus.OK,
		"start":      result,
		"chrome_cdp": cdpStatus,
		"status":     a.Status(),
	}, http.StatusOK)
}

func (a *App) handleRaybetBetSlipOpen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, map[string]string{"error": "method not allowed"}, http.StatusMethodNotAllowed)
		return
	}
	if !requireScanCommand(w, r) {
		return
	}
	if !a.requireCommandCooldown(w, "betslip_raybet", betSlipCommandCooldown) {
		return
	}
	body := RaybetBetSlipOpenRequest{}
	if r.URL.RawQuery != "" {
		body = raybetBetSlipRequestFromQuery(r.URL.Query())
	}
	if body.ProviderMatchID == "" && body.RuntimeRef == "" {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, map[string]string{"error": "invalid json"}, http.StatusBadRequest)
			return
		}
	}
	result, err := a.OpenRaybetBetSlip(r.Context(), body)
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusBadRequest)
		return
	}
	status := http.StatusOK
	if !result.OK {
		status = http.StatusFailedDependency
	}
	writeJSON(w, result, status)
}

func (a *App) handleStakeBetSlipOpen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, map[string]string{"error": "method not allowed"}, http.StatusMethodNotAllowed)
		return
	}
	if !requireScanCommand(w, r) {
		return
	}
	if !a.requireCommandCooldown(w, "betslip_stake", betSlipCommandCooldown) {
		return
	}
	body := StakeBetSlipOpenRequest{}
	if r.URL.RawQuery != "" {
		body = stakeBetSlipRequestFromQuery(r.URL.Query())
	}
	if body.ProviderMatchID == "" && body.RuntimeRef == "" {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, map[string]string{"error": "invalid json"}, http.StatusBadRequest)
			return
		}
	}
	result, err := a.OpenStakeBetSlip(r.Context(), body)
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusBadRequest)
		return
	}
	status := http.StatusOK
	if !result.OK {
		status = http.StatusFailedDependency
	}
	writeJSON(w, result, status)
}

func raybetBetSlipRequestFromQuery(query url.Values) RaybetBetSlipOpenRequest {
	body := RaybetBetSlipOpenRequest{
		ProviderMatchID: strings.TrimSpace(query.Get("provider_match_id")),
		RuntimeRef:      strings.TrimSpace(query.Get("runtime_ref")),
	}
	if body.ProviderMatchID == "" {
		body.ProviderMatchID = strings.TrimSpace(query.Get("match_id"))
	}
	if body.RuntimeRef == "" {
		body.RuntimeRef = strings.TrimSpace(query.Get("odds_id"))
	}
	if raw := strings.TrimSpace(query.Get("odds")); raw != "" {
		body.Odds, _ = strconv.ParseFloat(raw, 64)
	}
	body.BetAmount = betAmountFromQuery(query)
	return body
}

func stakeBetSlipRequestFromQuery(query url.Values) StakeBetSlipOpenRequest {
	body := StakeBetSlipOpenRequest{
		ProviderMatchID: strings.TrimSpace(query.Get("provider_match_id")),
		RuntimeRef:      strings.TrimSpace(query.Get("runtime_ref")),
	}
	if body.ProviderMatchID == "" {
		body.ProviderMatchID = strings.TrimSpace(query.Get("fixture_id"))
	}
	if raw := strings.TrimSpace(query.Get("odds")); raw != "" {
		body.Odds, _ = strconv.ParseFloat(raw, 64)
	}
	body.BetAmount = betAmountFromQuery(query)
	return body
}

func betAmountFromQuery(query url.Values) float64 {
	if raw := strings.TrimSpace(query.Get("bet_amount")); raw != "" {
		value, _ := strconv.ParseFloat(raw, 64)
		if value > 0 {
			return value
		}
	}
	if raw := strings.TrimSpace(query.Get("amount")); raw != "" {
		value, _ := strconv.ParseFloat(raw, 64)
		if value > 0 {
			return value
		}
	}
	return 0
}

func writeRaybetBetSlipHTML(w http.ResponseWriter, result RaybetBetSlipOpenResult, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	state := "失败"
	if result.OK {
		state = "已打开"
	}
	body := `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>Raybet 投注单</title>` +
		`<style>body{font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;background:#101617;color:#eaf3f3;margin:0;padding:32px}` +
		`main{max-width:760px;margin:auto;border:1px solid #2e3b40;border-radius:8px;padding:24px;background:#151c1f}` +
		`h1{margin:0 0 12px;font-size:26px}.ok{color:#9af0be}.bad{color:#ff6b8f}dl{display:grid;grid-template-columns:120px 1fr;gap:10px;margin-top:20px}` +
		`dt{color:#99a8ad;font-weight:800}dd{margin:0;word-break:break-all}pre{white-space:pre-wrap;background:#0b1012;border:1px solid #2e3b40;border-radius:6px;padding:12px}</style></head><body><main>` +
		`<h1 class="` + htmlClass(result.OK) + `">Raybet 投注单` + htmlEscape(state) + `</h1>` +
		`<p>` + htmlEscape(result.Message) + `</p><dl>` +
		`<dt>比赛</dt><dd>` + htmlEscape(result.ProviderMatchID) + `</dd>` +
		`<dt>盘口ID</dt><dd>` + htmlEscape(result.RuntimeRef) + `</dd>` +
		`<dt>作用域</dt><dd>` + htmlEscape(result.Target.ScopeLabel) + `</dd>` +
		`<dt>盘口</dt><dd>` + htmlEscape(result.Target.Market) + `</dd>` +
		`<dt>投注项</dt><dd>` + htmlEscape(result.Target.Selection) + `</dd>` +
		`<dt>赔率</dt><dd>` + htmlEscape(fmt.Sprintf("%.3f", result.Target.Odds)) + `</dd>` +
		`<dt>金额</dt><dd>` + htmlEscape(fmt.Sprintf("%.2f", result.Target.BetAmount)) + `</dd>` +
		`<dt>页面</dt><dd><a href="` + htmlEscape(result.URL) + `" target="_blank" rel="noopener noreferrer">打开 Raybet 比赛页</a></dd>` +
		`</dl><h2>投注单验证</h2><pre>` + htmlEscape(result.Verify.SlipText) + `</pre></main></body></html>`
	_, _ = w.Write([]byte(body))
}

func writeStakeBetSlipHTML(w http.ResponseWriter, result StakeBetSlipOpenResult, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	state := "失败"
	if result.OK {
		state = "已打开"
	}
	body := `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>Stake 投注单</title>` +
		`<style>body{font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;background:#101617;color:#eaf3f3;margin:0;padding:32px}` +
		`main{max-width:760px;margin:auto;border:1px solid #2e3b40;border-radius:8px;padding:24px;background:#151c1f}` +
		`h1{margin:0 0 12px;font-size:26px}.ok{color:#9af0be}.bad{color:#ff6b8f}dl{display:grid;grid-template-columns:120px 1fr;gap:10px;margin-top:20px}` +
		`dt{color:#99a8ad;font-weight:800}dd{margin:0;word-break:break-all}pre{white-space:pre-wrap;background:#0b1012;border:1px solid #2e3b40;border-radius:6px;padding:12px}</style></head><body><main>` +
		`<h1 class="` + htmlClass(result.OK) + `">Stake 投注单` + htmlEscape(state) + `</h1>` +
		`<p>` + htmlEscape(result.Message) + `</p><dl>` +
		`<dt>比赛</dt><dd>` + htmlEscape(result.ProviderMatchID) + `</dd>` +
		`<dt>盘口Ref</dt><dd>` + htmlEscape(result.RuntimeRef) + `</dd>` +
		`<dt>作用域</dt><dd>` + htmlEscape(result.Target.ScopeKey) + `</dd>` +
		`<dt>盘口</dt><dd>` + htmlEscape(result.Target.Market) + `</dd>` +
		`<dt>投注项</dt><dd>` + htmlEscape(result.Target.Selection) + `</dd>` +
		`<dt>赔率</dt><dd>` + htmlEscape(fmt.Sprintf("%.3f", result.Target.Odds)) + `</dd>` +
		`<dt>金额</dt><dd>` + htmlEscape(fmt.Sprintf("%.2f USDT", result.Target.BetAmount)) + `</dd>` +
		`<dt>页面</dt><dd><a href="` + htmlEscape(result.URL) + `" target="_blank" rel="noopener noreferrer">打开 Stake 比赛页</a></dd>` +
		`</dl><h2>投注单验证</h2><pre>` + htmlEscape(result.Verify.SlipText) + `</pre></main></body></html>`
	_, _ = w.Write([]byte(body))
}

func htmlClass(ok bool) string {
	if ok {
		return "ok"
	}
	return "bad"
}

func htmlEscape(value string) string {
	value = strings.ReplaceAll(value, "&", "&amp;")
	value = strings.ReplaceAll(value, "<", "&lt;")
	value = strings.ReplaceAll(value, ">", "&gt;")
	value = strings.ReplaceAll(value, `"`, "&quot;")
	value = strings.ReplaceAll(value, "'", "&#39;")
	return value
}

func wantsJSON(r *http.Request) bool {
	if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("format")), "json") {
		return true
	}
	return strings.Contains(strings.ToLower(r.Header.Get("accept")), "application/json")
}

func parseOptionalFloatParam(r *http.Request, name string) (float64, bool, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return 0, false, nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, true, err
	}
	return value, true, nil
}

func hasStakeSizingQuery(r *http.Request) bool {
	query := r.URL.Query()
	return strings.TrimSpace(query.Get("sizing_mode")) != "" || strings.TrimSpace(query.Get("sizing_amount")) != ""
}

func (a *App) parseStakeSizing(r *http.Request) (StakeSizing, error) {
	mode := strings.TrimSpace(r.URL.Query().Get("sizing_mode"))
	if mode == "" {
		mode = StakeSizingTotal
	}
	if !ValidStakeSizingMode(mode) {
		return StakeSizing{}, errors.New("invalid sizing_mode")
	}
	amount := a.cfg.Bankroll
	if raw := strings.TrimSpace(r.URL.Query().Get("sizing_amount")); raw != "" {
		parsed, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return StakeSizing{}, errors.New("invalid sizing_amount")
		}
		amount = parsed
	}
	if amount <= 0 {
		return StakeSizing{}, errors.New("invalid sizing_amount")
	}
	return StakeSizing{Mode: mode, Amount: amount}, nil
}

func (a *App) handleCoverage(w http.ResponseWriter, r *http.Request) {
	diag, err := a.CoverageDiagnostics()
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"coverage": diag}, http.StatusOK)
}

func (a *App) handleOddsUpdates(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	provider := strings.TrimSpace(r.URL.Query().Get("provider"))
	matchID := strings.TrimSpace(r.URL.Query().Get("match_id"))
	watchlistOnly := r.URL.Query().Get("watchlist_hit") == "1" || strings.EqualFold(r.URL.Query().Get("watchlist_hit"), "true")
	items, err := a.store.RecentOddsUpdateEvents(limit, provider, matchID, watchlistOnly)
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"odds_updates": items}, http.StatusOK)
}

func (a *App) handleStatic(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/")
	if path == "" {
		path = "index.html"
	}
	sub, _ := fs.Sub(embeddedWeb, "web")
	if _, err := fs.Stat(sub, path); err != nil {
		path = "index.html"
	}
	body, err := fs.ReadFile(sub, path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if contentType := mime.TypeByExtension(filepath.Ext(path)); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

func (a *App) handleAlertSound(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, map[string]string{"error": "method not allowed"}, http.StatusMethodNotAllowed)
		return
	}
	path, ok := findAlertSoundFile()
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "audio/mpeg")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, path)
}

func findAlertSoundFile() (string, bool) {
	if path, ok := findFileInParents(".", alertSoundFilename, 6); ok {
		return path, true
	}
	if _, sourceFile, _, ok := runtime.Caller(0); ok {
		sourceRoot := filepath.Clean(filepath.Join(filepath.Dir(sourceFile), "..", ".."))
		if path, ok := findFileInParents(sourceRoot, alertSoundFilename, 1); ok {
			return path, true
		}
	}
	if executable, err := os.Executable(); err == nil {
		if path, ok := findFileInParents(filepath.Dir(executable), alertSoundFilename, 6); ok {
			return path, true
		}
	}
	return "", false
}

func findFileInParents(startDir, filename string, maxDepth int) (string, bool) {
	dir, err := filepath.Abs(startDir)
	if err != nil {
		return "", false
	}
	for depth := 0; depth <= maxDepth; depth++ {
		path := filepath.Join(dir, filename)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", false
}

func writeJSON(w http.ResponseWriter, payload any, status int) {
	body, _ := json.MarshalIndent(payload, "", "  ")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func requireScanCommand(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get(scanCommandHeader) == scanCommandHeaderValue {
		return true
	}
	writeJSON(w, map[string]string{"error": "missing scan command header"}, http.StatusForbidden)
	return false
}

func (a *App) requireCommandCooldown(w http.ResponseWriter, name string, cooldown time.Duration) bool {
	if retryAfter, ok := a.commandCooldown(name, cooldown); ok {
		return true
	} else {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(retryAfter)))
		writeJSON(w, map[string]string{"error": "command rate limited"}, http.StatusTooManyRequests)
		return false
	}
}

func (a *App) commandCooldown(name string, cooldown time.Duration) (time.Duration, bool) {
	if cooldown <= 0 {
		return 0, true
	}
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lastCommandAt == nil {
		a.lastCommandAt = map[string]time.Time{}
	}
	if last := a.lastCommandAt[name]; !last.IsZero() {
		elapsed := now.Sub(last)
		if elapsed < cooldown {
			return cooldown - elapsed, false
		}
	}
	a.lastCommandAt[name] = now
	return 0, true
}

func retryAfterSeconds(value time.Duration) int {
	if value <= 0 {
		return 1
	}
	seconds := int((value + time.Second - time.Nanosecond) / time.Second)
	if seconds < 1 {
		return 1
	}
	return seconds
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w)
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			if isAllowedLocalOrigin(origin) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
			} else if r.Method == http.MethodOptions {
				writeJSON(w, map[string]string{"error": "origin not allowed"}, http.StatusForbidden)
				return
			}
		}
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, "+scanCommandHeader)
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", "default-src 'self'; connect-src 'self'; img-src 'self' data:; media-src 'self'; script-src 'self'; style-src 'self'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
}

func isAllowedLocalOrigin(origin string) bool {
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	switch strings.ToLower(parsed.Hostname()) {
	case "127.0.0.1", "localhost", "::1":
		return true
	default:
		return false
	}
}
