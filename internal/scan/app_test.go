package scan

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRuntimePruneRemovesStartedWatchlist(t *testing.T) {
	app, assets := newRuntimeTestApp(t)
	defer app.Close()

	matches := testRawMatches()
	if err := app.store.ReplaceRaw(matches); err != nil {
		t.Fatal(err)
	}
	events, watch, opportunities := BuildScan(assets, matches, 1000, 0, 24*60)
	if len(watch) != 2 || len(opportunities) != 1 {
		t.Fatalf("initial watch/opportunities=%d/%d want 2/1", len(watch), len(opportunities))
	}
	if err := app.store.ReplaceScan(events, watch, opportunities); err != nil {
		t.Fatal(err)
	}

	status, err := app.pruneExpiredScan(matches[0].StartTime.Add(2 * time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if status.RemovedMatches != 1 || status.RemovedWatchlist != 2 || status.ActiveWatchlist != 0 {
		t.Fatalf("bad prune status: %+v", status)
	}
	remainingWatch, err := app.store.Watchlist()
	if err != nil {
		t.Fatal(err)
	}
	if len(remainingWatch) != 0 {
		t.Fatalf("watch=%d want 0", len(remainingWatch))
	}
	remainingOpportunities, err := app.store.Opportunities()
	if err != nil {
		t.Fatal(err)
	}
	if len(remainingOpportunities) != 0 {
		t.Fatalf("opportunities=%d want 0", len(remainingOpportunities))
	}
	if app.Status().RuntimePrune.RemovedWatchlist != 2 {
		t.Fatalf("status did not expose prune result: %+v", app.Status().RuntimePrune)
	}
}

func TestExpiredLiveMarketUpdateDoesNotSaveOdds(t *testing.T) {
	app, assets := newRuntimeTestApp(t)
	defer app.Close()

	futureMatches := testRawMatches()
	events, watch, opportunities := BuildScan(assets, futureMatches, 1000, 0, 24*60)
	if len(watch) == 0 || watch[0].Raybet == nil {
		t.Fatalf("expected raybet watch item: %+v", watch)
	}
	expiredMatches := testRawMatches()
	for i := range expiredMatches {
		expiredMatches[i].StartTime = time.Now().Add(-5 * time.Minute).UTC().Truncate(time.Second)
	}
	if err := app.store.ReplaceRaw(expiredMatches); err != nil {
		t.Fatal(err)
	}
	if err := app.store.ReplaceScan(events, watch, opportunities); err != nil {
		t.Fatal(err)
	}

	update := *watch[0].Raybet
	update.Odds = 9.9
	update.LastUpdate = "runtime-expired"
	app.handleLiveMarket(update)

	remainingWatch, err := app.store.Watchlist()
	if err != nil {
		t.Fatal(err)
	}
	if len(remainingWatch) != 0 {
		t.Fatalf("watch=%d want 0 after expired update", len(remainingWatch))
	}
	live, err := app.store.LiveMarkets()
	if err != nil {
		t.Fatal(err)
	}
	saved := live[liveMarketKey(update.Provider, update.ProviderMatchID, update.RuntimeRef)]
	if saved.Odds == update.Odds || saved.LastUpdate == update.LastUpdate {
		t.Fatalf("expired update was saved: %+v", saved)
	}
}

func TestUnavailableWatchMarketIsDiscardedForCurrentScan(t *testing.T) {
	app, assets := newRuntimeTestApp(t)
	defer app.Close()

	matches := testRawMatches()
	if err := app.store.ReplaceRaw(matches); err != nil {
		t.Fatal(err)
	}
	events, watch, opportunities := BuildScan(assets, matches, 1000, 0, 24*60)
	if len(watch) == 0 || watch[0].Raybet == nil {
		t.Fatalf("expected raybet watch item: %+v", watch)
	}
	if err := app.store.ReplaceScan(events, watch, opportunities); err != nil {
		t.Fatal(err)
	}
	bad := watch[0].Raybet
	app.handleOddsUpdateEvent(OddsUpdateEvent{
		Provider:        "raybet",
		Source:          "wss",
		ProviderMatchID: bad.ProviderMatchID,
		RuntimeRef:      bad.RuntimeRef,
		Odds:            bad.Odds,
		Status:          "4",
		WatchlistHit:    true,
		Changed:         true,
		ReceivedAt:      time.Now(),
	})

	remainingWatch, err := app.store.Watchlist()
	if err != nil {
		t.Fatal(err)
	}
	if len(remainingWatch) != len(watch)-1 {
		t.Fatalf("watch=%d want %d after discard", len(remainingWatch), len(watch)-1)
	}
	if app.Status().RuntimeDiscard.DiscardedWatchlist != 1 {
		t.Fatalf("discard status not updated: %+v", app.Status().RuntimeDiscard)
	}
	eventsOut, err := app.store.RecentOddsUpdateEvents(1, "raybet", bad.ProviderMatchID, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(eventsOut) != 1 || eventsOut[0].UnavailableReason != "status=4，已废弃本轮扫描" {
		t.Fatalf("bad discard event: %+v", eventsOut)
	}
}

func TestRebuildPrunesExpiredRawMatchesFromDatabase(t *testing.T) {
	app, _ := newRuntimeTestApp(t)
	defer app.Close()

	matches := testRawMatches()
	for i := range matches {
		matches[i].StartTime = time.Now().Add(-5 * time.Minute).UTC().Truncate(time.Second)
	}
	if err := app.store.ReplaceRaw(matches); err != nil {
		t.Fatal(err)
	}
	before, err := app.store.Counts()
	if err != nil {
		t.Fatal(err)
	}
	if before["raw_matches"] == 0 || before["raw_markets"] == 0 {
		t.Fatalf("test setup did not create raw data: %+v", before)
	}

	if err := app.RebuildScan(context.Background()); err != nil {
		t.Fatal(err)
	}
	after, err := app.store.Counts()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"raw_matches", "raw_markets", "live_odds", "matched_events", "watchlist", "opportunities"} {
		if after[key] != 0 {
			t.Fatalf("%s=%d want 0 after rebuild prune; counts=%+v", key, after[key], after)
		}
	}
	if app.Status().RuntimePrune.RemovedMatches != len(matches) {
		t.Fatalf("removed matches status=%d want %d", app.Status().RuntimePrune.RemovedMatches, len(matches))
	}
}

func TestStartScanWithoutWatchlistFailsAndLogs(t *testing.T) {
	app, _ := newRuntimeTestApp(t)
	defer app.Close()

	if err := app.StartScan(1); err == nil {
		t.Fatal("expected start scan without watchlist to fail")
	}
	status := app.ScanRuntime()
	if status.Running {
		t.Fatalf("scan should not be running: %+v", status)
	}
	logs := app.ScanLogs(10)
	if len(logs) == 0 || logs[len(logs)-1].Type != "scan_start" {
		t.Fatalf("expected scan_start log, got %+v", logs)
	}
}

func TestStartStopScanControlsRuntime(t *testing.T) {
	app, assets := newRuntimeTestApp(t)
	defer app.Close()

	matches := testRawMatches()
	if err := app.store.ReplaceRaw(matches); err != nil {
		t.Fatal(err)
	}
	events, watch, opportunities := BuildScan(assets, matches, 1000, 0, 24*60)
	if err := app.store.ReplaceScan(events, watch, opportunities); err != nil {
		t.Fatal(err)
	}
	fake := &fakeRefreshCollector{matches: matches}
	app.collector = fake
	app.stakePoller.collector = fake

	if err := app.StartScan(1); err != nil {
		t.Fatal(err)
	}
	status := app.ScanRuntime()
	if !status.Running || status.IntervalSeconds != 1 || status.WatchlistCount != len(watch) {
		t.Fatalf("bad running status: %+v", status)
	}
	app.StopScan()
	status = app.ScanRuntime()
	if status.Running {
		t.Fatalf("scan should be stopped: %+v", status)
	}
	if app.stakePoller.Status() != "idle" {
		t.Fatalf("stake poller status=%s want idle", app.stakePoller.Status())
	}
}

func TestCollectFailurePreservesExistingRuntimeData(t *testing.T) {
	app, assets := newRuntimeTestApp(t)
	defer app.Close()

	matches := testRawMatches()
	if err := app.store.ReplaceRaw(matches); err != nil {
		t.Fatal(err)
	}
	events, watch, opportunities := BuildScan(assets, matches, 1000, 0, 24*60)
	if err := app.store.ReplaceScan(events, watch, opportunities); err != nil {
		t.Fatal(err)
	}
	fake := &fakeRefreshCollector{matches: matches}
	app.stakePoller.collector = fake
	if err := app.StartScan(60); err != nil {
		t.Fatal(err)
	}

	app.collector = failingCollector{err: errors.New("stake timeout")}
	if err := app.Collect(context.Background()); err == nil {
		t.Fatal("expected collect failure")
	}
	status := app.ScanRuntime()
	if !status.Running {
		t.Fatalf("failed collect should not stop running scan: %+v", status)
	}
	remainingWatch, err := app.store.Watchlist()
	if err != nil {
		t.Fatal(err)
	}
	if len(remainingWatch) != len(watch) {
		t.Fatalf("watchlist changed after failed collect: got %d want %d", len(remainingWatch), len(watch))
	}
}

func TestCollectReloadsConfiguredAssets(t *testing.T) {
	dir := t.TempDir()
	exportPath := filepath.Join(dir, "export.json")
	oldSnapshot := testSnapshot()
	oldSnapshot.GeneratedAt = "2026-06-12T02:26:06Z"
	writeTestSnapshot(t, exportPath, oldSnapshot)
	oldAssets, err := LoadAssets(exportPath)
	if err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(Config{
		DBPath:                 filepath.Join(dir, "scan.db"),
		ExportJSONPath:         exportPath,
		Bankroll:               1000,
		MinEdgePct:             0,
		AllowedTimeDiffMinutes: 24 * 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.mu.Lock()
	app.assets = oldAssets
	app.mu.Unlock()

	newSnapshot := testSnapshot()
	newSnapshot.GeneratedAt = "2026-06-16T05:17:02Z"
	writeTestSnapshot(t, exportPath, newSnapshot)
	capture := &captureAssetCollector{}
	app.collector = capture
	if err := app.Collect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if capture.generatedAt != newSnapshot.GeneratedAt {
		t.Fatalf("collector saw generated_at=%q want %q", capture.generatedAt, newSnapshot.GeneratedAt)
	}
	if got := app.Status().AssetGeneratedAt; got != newSnapshot.GeneratedAt {
		t.Fatalf("status generated_at=%q want %q", got, newSnapshot.GeneratedAt)
	}
}

func TestReplaceRawDoesNotSeedLiveOdds(t *testing.T) {
	app, _ := newRuntimeTestApp(t)
	defer app.Close()

	if err := app.store.ReplaceRaw(testRawMatches()); err != nil {
		t.Fatal(err)
	}
	counts, err := app.store.Counts()
	if err != nil {
		t.Fatal(err)
	}
	if counts["raw_markets"] == 0 {
		t.Fatalf("test setup did not create raw markets: %+v", counts)
	}
	if counts["live_odds"] != 0 {
		t.Fatalf("live_odds=%d want 0 after raw replace", counts["live_odds"])
	}
}

func TestOpenStoreConfiguresWALAutocheckpoint(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "scan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var checkpointPages int
	if err := store.db.QueryRow(`PRAGMA wal_autocheckpoint`).Scan(&checkpointPages); err != nil {
		t.Fatal(err)
	}
	if checkpointPages != 1000 {
		t.Fatalf("wal_autocheckpoint=%d want 1000", checkpointPages)
	}
}

func TestScanLogBufferKeepsRecentEntries(t *testing.T) {
	buf := newScanLogBuffer(3)
	for i := 0; i < 5; i++ {
		buf.Add(ScanLog{Type: "test", Message: "entry"})
	}
	logs := buf.Recent(10)
	if len(logs) != 3 {
		t.Fatalf("logs=%d want 3", len(logs))
	}
	if logs[0].ID != 3 || logs[2].ID != 5 {
		t.Fatalf("bad retained ids: %+v", logs)
	}
}

func TestOpportunitiesAPIStoppedReturnsEmptyWithSizing(t *testing.T) {
	app, assets := newRuntimeTestApp(t)
	defer app.Close()

	matches := testRawMatches()
	events, watch, opportunities := BuildScan(assets, matches, 1000, 0, 24*60)
	if err := app.store.ReplaceScan(events, watch, opportunities); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/opportunities?min_edge_pct=-3&sizing_mode=fixed_raybet&sizing_amount=500", nil)
	rec := httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		ScanRunning   bool          `json:"scan_running"`
		SizingMode    string        `json:"sizing_mode"`
		SizingAmount  float64       `json:"sizing_amount"`
		Opportunities []Opportunity `json:"opportunities"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.ScanRunning || len(body.Opportunities) != 0 {
		t.Fatalf("stopped response should be empty: %+v", body)
	}
	if body.SizingMode != StakeSizingFixedRaybet || body.SizingAmount != 500 {
		t.Fatalf("bad sizing echo: %+v", body)
	}
}

func TestOpportunitiesAPIRejectsInvalidSizing(t *testing.T) {
	app, _ := newRuntimeTestApp(t)
	defer app.Close()

	req := httptest.NewRequest(http.MethodGet, "/api/opportunities?sizing_mode=bad&sizing_amount=500", nil)
	rec := httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestExchangeRateManualAPI(t *testing.T) {
	app, _ := newRuntimeTestApp(t)
	defer app.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/exchange-rate/manual", strings.NewReader(`{"usdt_cny_rate":6.76}`))
	req.Header.Set("content-type", "application/json")
	authorizeScanCommand(req)
	rec := httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		ExchangeRate ExchangeRateStatus `json:"exchange_rate"`
		Status       Status             `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.ExchangeRate.USDTCNYRate != 6.76 || body.ExchangeRate.Status != "manual" {
		t.Fatalf("bad exchange rate response: %+v", body.ExchangeRate)
	}
	if body.Status.ExchangeRate.USDTCNYRate != 6.76 {
		t.Fatalf("status missing exchange rate: %+v", body.Status.ExchangeRate)
	}
}

func TestExchangeRateManualAPIRejectsInvalidRate(t *testing.T) {
	app, _ := newRuntimeTestApp(t)
	defer app.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/exchange-rate/manual", strings.NewReader(`{"usdt_cny_rate":0}`))
	req.Header.Set("content-type", "application/json")
	authorizeScanCommand(req)
	rec := httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestCommandAPIRequiresScanCommandHeader(t *testing.T) {
	app, _ := newRuntimeTestApp(t)
	defer app.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/scan/stop", nil)
	rec := httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/scan/stop", nil)
	authorizeScanCommand(req)
	rec = httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("authorized status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHTTPResponsesIncludeLocalSecurityHeaders(t *testing.T) {
	app, _ := newRuntimeTestApp(t)
	defer app.Close()

	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	rec := httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options=%q", got)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("X-Frame-Options=%q", got)
	}
	if got := rec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'self'") {
		t.Fatalf("Content-Security-Policy=%q", got)
	}
}

func TestCommandAPIRateLimitsRebuild(t *testing.T) {
	app, _ := newRuntimeTestApp(t)
	defer app.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/scan/rebuild", nil)
	authorizeScanCommand(req)
	rec := httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("first rebuild status=%d body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/scan/rebuild", nil)
	authorizeScanCommand(req)
	rec = httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second rebuild status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got == "" {
		t.Fatalf("Retry-After header missing")
	}
}

type failingCollector struct {
	err error
}

func (f failingCollector) Collect(ctx context.Context, assets *AssetIndex) ([]RawMatch, error) {
	return nil, f.err
}

func (f failingCollector) RefreshStakeFixtures(ctx context.Context, fixtureIDs []string, assets *AssetIndex) ([]RawMatch, error) {
	return nil, f.err
}

type captureAssetCollector struct {
	generatedAt string
}

func (c *captureAssetCollector) Collect(ctx context.Context, assets *AssetIndex) ([]RawMatch, error) {
	if assets != nil {
		c.generatedAt = assets.Snapshot.GeneratedAt
	}
	return nil, nil
}

func (c *captureAssetCollector) RefreshStakeFixtures(ctx context.Context, fixtureIDs []string, assets *AssetIndex) ([]RawMatch, error) {
	return nil, nil
}

func authorizeScanCommand(req *http.Request) {
	req.Header.Set(scanCommandHeader, scanCommandHeaderValue)
}

func newRuntimeTestApp(t *testing.T) (*App, *AssetIndex) {
	t.Helper()
	assets := mustTestAssets(t)
	app, err := NewApp(Config{
		DBPath:                 filepath.Join(t.TempDir(), "scan.db"),
		StakeAPIKey:            "test-key",
		Bankroll:               1000,
		MinEdgePct:             0,
		AllowedTimeDiffMinutes: 24 * 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	app.mu.Lock()
	app.assets = assets
	app.mu.Unlock()
	return app, assets
}

func writeTestSnapshot(t *testing.T, path string, snapshot ExportSnapshot) {
	t.Helper()
	body, _ := json.Marshal(snapshot)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
}
