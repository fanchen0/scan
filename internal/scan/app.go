package scan

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

const runtimePruneInterval = 30 * time.Second

type App struct {
	cfg                          Config
	store                        *Store
	assets                       *AssetIndex
	collector                    Collector
	raybetWSS                    *RaybetWSSClient
	stakePoller                  *StakePoller
	server                       *http.Server
	events                       *EventHub
	scanLogs                     *scanLogBuffer
	mu                           sync.RWMutex
	scanMu                       sync.Mutex
	scanCancel                   context.CancelFunc
	scanRunning                  bool
	scanIntervalSeconds          int
	scanRoundInFlight            bool
	scanWatchlistCount           int
	scanLastRound                time.Time
	scanLastStart                time.Time
	scanLastStop                 time.Time
	scanLastError                string
	lastCollect                  time.Time
	lastRebuild                  time.Time
	lastCommandAt                map[string]time.Time
	lastRuntimePrune             time.Time
	lastRuntimePruneRemovedMatch int
	lastRuntimePruneRemovedWatch int
	lastRuntimePruneActiveWatch  int
	runtimeDiscardedWatch        int
	runtimeDiscardActiveWatch    int
	exchangeRate                 ExchangeRateStatus
	lastError                    string
}

func NewApp(cfg Config) (*App, error) {
	store, err := OpenStore(cfg.DBPath)
	if err != nil {
		return nil, err
	}
	app := &App{
		cfg:                 cfg,
		store:               store,
		events:              NewEventHub(),
		scanLogs:            newScanLogBuffer(scanLogCapacity),
		scanIntervalSeconds: defaultScanIntervalSeconds,
		exchangeRate:        ExchangeRateStatus{Status: "missing"},
	}
	app.collector = NewCollector(cfg)
	app.raybetWSS = NewRaybetWSSClient(cfg, app.handleLiveMarket, app.handleOddsUpdateEvent)
	app.stakePoller = NewStakePoller(cfg, app.collector, app.handleLiveMarket, app.handleOddsUpdateEvent)
	return app, nil
}

func (a *App) Close() error {
	a.stopScanRuntime(false, "")
	if a.raybetWSS != nil {
		a.raybetWSS.Stop()
	}
	if a.stakePoller != nil {
		a.stakePoller.Stop()
	}
	return a.store.Close()
}

func (a *App) Start(ctx context.Context) error {
	go a.refreshExchangeRate(ctx)
	if a.cfg.AutoLoadAssetsOnStartup {
		if err := a.ReloadAssets(); err != nil {
			a.setError(err)
			log.Printf("assets: %v", err)
		}
	}
	if a.cfg.AutoCollectOnStartup {
		if err := a.Collect(ctx); err != nil {
			a.setError(err)
			log.Printf("collect: %v", err)
		}
	}
	if a.cfg.AutoRebuildOnStartup {
		if err := a.RebuildScan(ctx); err != nil {
			a.setError(err)
			log.Printf("rebuild: %v", err)
		}
	}
	a.startRuntimePruner(ctx)
	a.server = &http.Server{Addr: a.cfg.Addr, Handler: a.routes()}
	go func() {
		log.Printf("scan listening on http://%s", a.cfg.Addr)
		if err := a.server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.setError(err)
			log.Printf("http: %v", err)
		}
	}()
	return nil
}

func (a *App) handleLiveMarket(market RawMarket) {
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	if _, err := a.pruneExpiredScanLocked(time.Now()); err != nil {
		a.setError(err)
		return
	}
	watch, err := a.store.Watchlist()
	if err != nil {
		a.setError(err)
		return
	}
	if !watchContainsMarket(watch, market) {
		return
	}
	if err := a.store.SaveLiveMarket(market); err != nil {
		a.setError(err)
		return
	}
	live, err := a.store.LiveMarkets()
	if err != nil {
		a.setError(err)
		return
	}
	watch = ApplyLiveMarkets(watch, live)
	a.mu.RLock()
	assets := a.assets
	a.mu.RUnlock()
	if assets == nil {
		a.events.Publish("odds", market)
		return
	}
	opportunities := CalculateOpportunities(watch, assets, a.cfg.Bankroll, a.cfg.MinEdgePct)
	if err := a.store.ReplaceOpportunities(opportunities); err != nil {
		a.setError(err)
		return
	}
	if err := a.store.MarkRecentOddsUpdateSaved(market.Provider, market.ProviderMatchID, market.RuntimeRef, market.LastUpdate, true); err != nil {
		a.setError(err)
	}
	a.addMarketScanLog("info", "odds_update", "赔率更新并重算打水机会", market, map[string]any{"provider": market.Provider})
	a.events.Publish("odds", market)
	a.events.Publish("opportunities", map[string]any{"count": len(opportunities)})
}

func (a *App) handleOddsUpdateEvent(event OddsUpdateEvent) {
	if event.Provider == "" || event.ProviderMatchID == "" || event.RuntimeRef == "" {
		return
	}
	if event.ReceivedAt.IsZero() {
		event.ReceivedAt = time.Now()
	}
	if market, ok, err := a.store.RawMarket(event.Provider, event.ProviderMatchID, event.RuntimeRef); err == nil && ok {
		event.RawMarketFound = true
		event.GameType = market.GameType
		event.DisplayMarket = market.DisplayMarket
		event.RawScopeSignature = market.RawScopeSignature
		event.RawMarketSignature = market.RawMarketSignature
		event.RawOptionSignature = market.RawOptionSignature
		event.StandardMarketOptionID = market.StandardMarketOptionID
		event.StandardLabel = market.StandardLabel
	} else if err != nil {
		a.setError(err)
		return
	}
	if reason := invalidOddsReason(event.Odds); reason != "" {
		event.UnavailableReason = reason
	} else if event.Status != "" && !isAvailableStatus(event.Status) {
		event.UnavailableReason = "status=" + event.Status
	}
	if event.WatchlistHit && event.UnavailableReason != "" {
		event.UnavailableReason += "，已废弃本轮扫描"
		market := RawMarket{
			Provider:        event.Provider,
			ProviderMatchID: event.ProviderMatchID,
			RuntimeRef:      event.RuntimeRef,
		}
		a.scanMu.Lock()
		if _, err := a.pruneExpiredScanLocked(time.Now()); err != nil {
			a.scanMu.Unlock()
			a.setError(err)
			return
		}
		if _, err := a.discardMarketLocked(market); err != nil {
			a.scanMu.Unlock()
			a.setError(err)
			return
		}
		a.scanMu.Unlock()
	}
	if err := a.store.SaveOddsUpdateEvent(event); err != nil {
		a.setError(err)
		return
	}
	if event.WatchlistHit && (event.Changed || event.UnavailableReason != "") {
		level := "info"
		kind := "odds_change"
		message := "盘口赔率变化"
		if event.UnavailableReason != "" {
			level = "warn"
			kind = "market_discard"
			message = event.UnavailableReason
		}
		a.addScanLog(level, kind, message, map[string]any{
			"provider":          event.Provider,
			"provider_match_id": event.ProviderMatchID,
			"runtime_ref":       event.RuntimeRef,
			"odds":              event.Odds,
			"previous_odds":     event.PreviousOdds,
			"status":            event.Status,
		})
	}
	a.events.Publish("odds_update_event", event)
}

func isAvailableStatus(status string) bool {
	status = strings.TrimSpace(status)
	return status == "1" || strings.EqualFold(status, "active") || strings.EqualFold(status, "true") || strings.EqualFold(status, "open")
}

func (a *App) Shutdown(ctx context.Context) error {
	a.stopScanRuntime(false, "")
	if a.raybetWSS != nil {
		a.raybetWSS.Stop()
	}
	if a.stakePoller != nil {
		a.stakePoller.Stop()
	}
	if a.server != nil {
		return a.server.Shutdown(ctx)
	}
	return nil
}

func (a *App) ReloadAssets() error {
	assets, err := LoadAssets(a.cfg.ExportJSONPath)
	if err != nil {
		a.setError(err)
		return err
	}
	if err := a.store.SaveAssets(assets.Snapshot); err != nil {
		a.setError(err)
		return err
	}
	a.mu.Lock()
	a.assets = assets
	a.lastError = ""
	a.mu.Unlock()
	a.events.Publish("assets", map[string]any{"ready_for_scan": assets.Snapshot.ReadyForScan, "generated_at": assets.Snapshot.GeneratedAt})
	return nil
}

func (a *App) assetsForCommand() (*AssetIndex, error) {
	if strings.TrimSpace(a.cfg.ExportJSONPath) != "" {
		if err := a.ReloadAssets(); err != nil {
			return nil, err
		}
	}
	a.mu.RLock()
	assets := a.assets
	a.mu.RUnlock()
	if assets == nil {
		return nil, errors.New("standard assets not loaded")
	}
	return assets, nil
}

func (a *App) Collect(ctx context.Context) error {
	assets, err := a.assetsForCommand()
	if err != nil {
		a.setError(err)
		return err
	}
	matches, err := a.collector.Collect(ctx, assets)
	if err != nil {
		a.setError(err)
		return err
	}
	a.stopScanRuntime(true, "采集开始，已停止当前扫描")
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	if err := a.store.ReplaceRaw(matches); err != nil {
		a.setError(err)
		return err
	}
	a.setRuntimePruneStatus(time.Now(), RuntimePruneStatus{})
	a.setRuntimeDiscardStatus(RuntimeDiscardStatus{})
	a.syncScanTargets(nil)
	a.mu.Lock()
	a.lastCollect = time.Now()
	a.lastError = ""
	a.mu.Unlock()
	a.events.Publish("collect", map[string]any{"matches": len(matches)})
	a.addScanLog("info", "collect", "采集完成，扫描目标已清空，需重建后重新开始扫描", map[string]any{"matches": len(matches)})
	return nil
}

func (a *App) RebuildScan(ctx context.Context) error {
	assets, err := a.assetsForCommand()
	if err != nil {
		a.setError(err)
		return err
	}
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	rawPrune, err := a.store.PruneExpiredRawMatches(time.Now(), scanStartBuffer)
	if err != nil {
		a.setError(err)
		return err
	}
	matches, err := a.store.RawMatches()
	if err != nil {
		a.setError(err)
		return err
	}
	events, watch, opportunities := BuildScan(assets, matches, a.cfg.Bankroll, a.cfg.MinEdgePct, a.cfg.AllowedTimeDiffMinutes)
	if err := a.store.ReplaceScan(events, watch, opportunities); err != nil {
		a.setError(err)
		return err
	}
	a.setRuntimePruneStatus(time.Now(), RuntimePruneStatus{RemovedMatches: rawPrune.RemovedMatches, ActiveWatchlist: len(watch)})
	a.setRuntimeDiscardStatus(RuntimeDiscardStatus{ActiveWatchlist: len(watch)})
	a.mu.Lock()
	a.lastRebuild = time.Now()
	a.lastError = ""
	a.mu.Unlock()
	a.events.Publish("scan", map[string]any{"matches": len(events), "watchlist": len(watch), "opportunities": len(opportunities)})
	a.syncScanTargets(watch)
	a.addScanLog("info", "scan_rebuild", "扫描目标已重建", map[string]any{"matches": len(events), "watchlist": len(watch), "opportunities": len(opportunities), "removed_matches": rawPrune.RemovedMatches})
	return nil
}

func (a *App) Status() Status {
	counts, _ := a.store.Counts()
	byProvider, _ := a.store.RuntimeStats()
	scanRuntime := a.ScanRuntime()
	chromeCDP := a.ChromeCDPStatus(context.Background(), false, "")
	a.mu.RLock()
	defer a.mu.RUnlock()
	status := Status{
		OK:                  a.lastError == "",
		Addr:                a.cfg.Addr,
		DBPath:              a.cfg.DBPath,
		ExportJSONPath:      a.cfg.ExportJSONPath,
		RaybetWSS:           a.raybetWSS.Status(),
		RaybetOrigin:        strings.TrimRight(a.cfg.RaybetOrigin, "/"),
		StakeAPI:            a.stakePoller.Status(),
		LastCollectAt:       a.lastCollect,
		LastRebuildAt:       a.lastRebuild,
		RawMatchCount:       counts["raw_matches"],
		RawMarketCount:      counts["raw_markets"],
		LiveOddsCount:       counts["live_odds"],
		MatchedEventCount:   counts["matched_events"],
		WatchlistCount:      counts["watchlist"],
		OpportunityCount:    counts["opportunities"],
		LastRaybetMessageAt: a.raybetWSS.LastMessageAt(),
		RaybetWSSStats:      a.raybetWSS.Stats(),
		LastStakePollAt:     a.stakePoller.LastPollAt(),
		LastRuntimePruneAt:  a.lastRuntimePrune,
		RuntimePrune: RuntimePruneStatus{
			RemovedMatches:   a.lastRuntimePruneRemovedMatch,
			RemovedWatchlist: a.lastRuntimePruneRemovedWatch,
			ActiveWatchlist:  a.lastRuntimePruneActiveWatch,
		},
		RuntimeDiscard: RuntimeDiscardStatus{
			DiscardedWatchlist: a.runtimeDiscardedWatch,
			ActiveWatchlist:    a.runtimeDiscardActiveWatch,
		},
		ScanRuntime:  scanRuntime,
		ExchangeRate: a.exchangeRateStatusLocked(),
		ChromeCDP:    chromeCDP,
		ByProvider:   byProvider,
		LastError:    a.lastError,
	}
	if a.assets != nil {
		status.AssetsLoaded = true
		status.AssetGeneratedAt = a.assets.Snapshot.GeneratedAt
		status.AssetReadyForScan = a.assets.Snapshot.ReadyForScan
	}
	return status
}

func (a *App) CoverageDiagnostics() (CoverageDiagnostics, error) {
	matches, err := a.store.RawMatches()
	if err != nil {
		return CoverageDiagnostics{}, err
	}
	a.mu.RLock()
	assets := a.assets
	a.mu.RUnlock()
	return BuildCoverageDiagnostics(assets, matches, a.cfg.AllowedTimeDiffMinutes), nil
}

func (a *App) startRuntimePruner(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(runtimePruneInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := a.pruneExpiredScan(time.Now()); err != nil {
					a.setError(err)
					log.Printf("runtime prune: %v", err)
				}
			}
		}
	}()
}

func (a *App) pruneExpiredScan(now time.Time) (RuntimePruneStatus, error) {
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	return a.pruneExpiredScanLocked(now)
}

func (a *App) pruneExpiredScanLocked(now time.Time) (RuntimePruneStatus, error) {
	a.mu.RLock()
	assets := a.assets
	a.mu.RUnlock()
	if assets == nil {
		return RuntimePruneStatus{}, nil
	}
	matchedEvents, err := a.store.MatchedEvents()
	if err != nil {
		return RuntimePruneStatus{}, err
	}
	matches, err := a.store.RawMatches()
	if err != nil {
		return RuntimePruneStatus{}, err
	}
	watch, err := a.store.Watchlist()
	if err != nil {
		return RuntimePruneStatus{}, err
	}
	filtered, status := FilterRuntimeWatchlist(matchedEvents, matches, watch, now, scanStartBuffer)
	if status.RemovedWatchlist > 0 {
		live, err := a.store.LiveMarkets()
		if err != nil {
			return RuntimePruneStatus{}, err
		}
		filtered = ApplyLiveMarkets(filtered, live)
		opportunities := CalculateOpportunities(filtered, assets, a.cfg.Bankroll, a.cfg.MinEdgePct)
		if err := a.store.UpdateRuntimeScan(filtered, opportunities); err != nil {
			return RuntimePruneStatus{}, err
		}
		a.syncScanTargets(filtered)
		a.addScanLog("warn", "scan_prune", "已移除开赛或不可扫比赛", map[string]any{"removed_matches": status.RemovedMatches, "removed_watchlist": status.RemovedWatchlist, "active_watchlist": status.ActiveWatchlist})
		a.events.Publish("scan_prune", status)
	}
	a.setRuntimePruneStatus(now, status)
	return status, nil
}

func (a *App) setRuntimePruneStatus(now time.Time, status RuntimePruneStatus) {
	a.mu.Lock()
	a.lastRuntimePrune = now
	a.lastRuntimePruneRemovedMatch = status.RemovedMatches
	a.lastRuntimePruneRemovedWatch = status.RemovedWatchlist
	a.lastRuntimePruneActiveWatch = status.ActiveWatchlist
	a.mu.Unlock()
}

func (a *App) discardMarketLocked(market RawMarket) (RuntimeDiscardStatus, error) {
	a.mu.RLock()
	assets := a.assets
	a.mu.RUnlock()
	watch, err := a.store.Watchlist()
	if err != nil {
		return RuntimeDiscardStatus{}, err
	}
	filtered := make([]WatchItem, 0, len(watch))
	for _, item := range watch {
		if watchItemContainsMarket(item, market) {
			continue
		}
		filtered = append(filtered, item)
	}
	status := RuntimeDiscardStatus{
		DiscardedWatchlist: len(watch) - len(filtered),
		ActiveWatchlist:    len(filtered),
	}
	if status.DiscardedWatchlist == 0 {
		a.setRuntimeDiscardActiveWatch(status.ActiveWatchlist)
		return status, nil
	}
	var opportunities []Opportunity
	if assets != nil {
		live, err := a.store.LiveMarkets()
		if err != nil {
			return RuntimeDiscardStatus{}, err
		}
		filtered = ApplyLiveMarkets(filtered, live)
		opportunities = CalculateOpportunities(filtered, assets, a.cfg.Bankroll, a.cfg.MinEdgePct)
	}
	if err := a.store.UpdateRuntimeScan(filtered, opportunities); err != nil {
		return RuntimeDiscardStatus{}, err
	}
	a.syncScanTargets(filtered)
	a.addRuntimeDiscardStatus(status)
	a.addScanLog("warn", "market_discard", "盘口已从本轮扫描移除", map[string]any{"discarded_watchlist": status.DiscardedWatchlist, "active_watchlist": status.ActiveWatchlist})
	a.events.Publish("market_discard", status)
	return status, nil
}

func (a *App) setRuntimeDiscardStatus(status RuntimeDiscardStatus) {
	a.mu.Lock()
	a.runtimeDiscardedWatch = status.DiscardedWatchlist
	a.runtimeDiscardActiveWatch = status.ActiveWatchlist
	a.mu.Unlock()
}

func (a *App) addRuntimeDiscardStatus(status RuntimeDiscardStatus) {
	a.mu.Lock()
	a.runtimeDiscardedWatch += status.DiscardedWatchlist
	a.runtimeDiscardActiveWatch = status.ActiveWatchlist
	a.mu.Unlock()
}

func (a *App) setRuntimeDiscardActiveWatch(active int) {
	a.mu.Lock()
	a.runtimeDiscardActiveWatch = active
	a.mu.Unlock()
}

func watchContainsMarket(watch []WatchItem, market RawMarket) bool {
	for _, item := range watch {
		if watchItemContainsMarket(item, market) {
			return true
		}
	}
	return false
}

func watchItemContainsMarket(item WatchItem, market RawMarket) bool {
	if item.Raybet != nil && market.Provider == "raybet" &&
		item.Raybet.ProviderMatchID == market.ProviderMatchID &&
		item.Raybet.RuntimeRef == market.RuntimeRef {
		return true
	}
	if item.Stake != nil && market.Provider == "stake" &&
		item.Stake.ProviderMatchID == market.ProviderMatchID &&
		item.Stake.RuntimeRef == market.RuntimeRef {
		return true
	}
	return false
}

func (a *App) setError(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		a.lastError = err.Error()
	}
}
