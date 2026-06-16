package scan

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	defaultScanIntervalSeconds = 1
	scanLogCapacity            = 500
)

type scanLogBuffer struct {
	mu     sync.Mutex
	nextID int64
	limit  int
	items  []ScanLog
}

func newScanLogBuffer(limit int) *scanLogBuffer {
	if limit <= 0 {
		limit = scanLogCapacity
	}
	return &scanLogBuffer{limit: limit}
}

func (b *scanLogBuffer) Add(entry ScanLog) ScanLog {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextID++
	entry.ID = b.nextID
	if entry.At.IsZero() {
		entry.At = time.Now()
	}
	b.items = append(b.items, entry)
	if len(b.items) > b.limit {
		copy(b.items, b.items[len(b.items)-b.limit:])
		b.items = b.items[:b.limit]
	}
	return entry
}

func (b *scanLogBuffer) Recent(limit int) []ScanLog {
	b.mu.Lock()
	defer b.mu.Unlock()
	if limit <= 0 || limit > b.limit {
		limit = b.limit
	}
	if limit > len(b.items) {
		limit = len(b.items)
	}
	out := make([]ScanLog, limit)
	copy(out, b.items[len(b.items)-limit:])
	return out
}

func (a *App) StartScan(intervalSeconds int) error {
	if intervalSeconds < defaultScanIntervalSeconds {
		intervalSeconds = defaultScanIntervalSeconds
	}
	if _, err := a.pruneExpiredScan(time.Now()); err != nil {
		a.addScanLog("error", "scan_start", "启动扫描前清理过期比赛失败", map[string]any{"error": err.Error()})
		return err
	}
	watch, err := a.readyScanWatchlist()
	if err != nil {
		a.addScanLog("error", "scan_start", "启动扫描前读取 watchlist 失败", map[string]any{"error": err.Error()})
		return err
	}
	if len(watch) == 0 {
		err := errors.New("当前没有可扫描的对冲盘口")
		a.addScanLog("warn", "scan_start", err.Error(), nil)
		a.setScanLastError(err.Error())
		return err
	}

	a.stopScanRuntime(false, "")
	ctx, cancel := context.WithCancel(context.Background())
	now := time.Now()
	a.mu.Lock()
	a.scanRunning = true
	a.scanCancel = cancel
	a.scanIntervalSeconds = intervalSeconds
	a.scanWatchlistCount = len(watch)
	a.scanLastStart = now
	a.scanLastError = ""
	a.mu.Unlock()

	a.raybetWSS.UpdateWatchlist(watch)
	a.stakePoller.SetWatchlist(watch)
	a.addScanLog("info", "scan_start", "扫描已启动", map[string]any{
		"interval_seconds": intervalSeconds,
		"watchlist":        len(watch),
	})
	go a.runScanLoop(ctx, time.Duration(intervalSeconds)*time.Second)
	return nil
}

func (a *App) StopScan() {
	a.stopScanRuntime(true, "扫描已停止")
}

func (a *App) stopScanRuntime(logStop bool, message string) {
	a.mu.Lock()
	wasRunning := a.scanRunning
	cancel := a.scanCancel
	a.scanRunning = false
	a.scanCancel = nil
	a.scanRoundInFlight = false
	if wasRunning {
		a.scanLastStop = time.Now()
	}
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.raybetWSS.UpdateWatchlist(nil)
	a.stakePoller.SetWatchlist(nil)
	if logStop && wasRunning {
		if message == "" {
			message = "扫描已停止"
		}
		a.addScanLog("info", "scan_stop", message, nil)
	}
}

func (a *App) ScanRuntime() ScanRuntimeStatus {
	a.mu.RLock()
	interval := a.scanIntervalSeconds
	if interval <= 0 {
		interval = defaultScanIntervalSeconds
	}
	state := "stopped"
	if a.scanRunning {
		state = "running"
	}
	status := ScanRuntimeStatus{
		Running:         a.scanRunning,
		State:           state,
		IntervalSeconds: interval,
		WatchlistCount:  a.scanWatchlistCount,
		RoundInFlight:   a.scanRoundInFlight,
		LastRoundAt:     a.scanLastRound,
		LastStartedAt:   a.scanLastStart,
		LastStoppedAt:   a.scanLastStop,
		LastError:       a.scanLastError,
	}
	a.mu.RUnlock()
	if !status.Running {
		if watch, err := a.store.Watchlist(); err == nil {
			status.WatchlistCount = len(readyScanWatchItems(watch))
		}
	}
	return status
}

func (a *App) ScanLogs(limit int) []ScanLog {
	return a.scanLogs.Recent(limit)
}

func (a *App) runScanLoop(ctx context.Context, interval time.Duration) {
	for {
		if ctx.Err() != nil {
			return
		}
		start := time.Now()
		a.mu.Lock()
		if !a.scanRunning {
			a.mu.Unlock()
			return
		}
		a.scanRoundInFlight = true
		a.mu.Unlock()

		stats, err := a.runScanRound(ctx)

		a.mu.Lock()
		a.scanRoundInFlight = false
		a.scanLastRound = time.Now()
		if err != nil {
			a.scanLastError = err.Error()
		} else {
			a.scanLastError = ""
		}
		a.mu.Unlock()

		if ctx.Err() != nil && !a.isScanRunning() {
			return
		}
		if err != nil {
			a.addScanLog("error", "scan_round", "扫描轮失败", map[string]any{"error": err.Error()})
		} else {
			data := map[string]any{
				"duration_ms":       time.Since(start).Milliseconds(),
				"watchlist":         stats.Watchlist,
				"fixtures":          stats.Fixtures,
				"changed":           stats.Changed,
				"unavailable":       stats.Unavailable,
				"removed_matches":   stats.RemovedMatches,
				"removed_watchlist": stats.RemovedWatchlist,
				"opportunities":     stats.Opportunities,
			}
			a.addScanLog("info", "scan_round", "扫描轮完成", data)
		}

		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return
		case <-timer.C:
		}
	}
}

type scanRoundStats struct {
	Watchlist        int
	Fixtures         int
	Changed          int
	Unavailable      int
	RemovedMatches   int
	RemovedWatchlist int
	Opportunities    int
}

func (a *App) runScanRound(ctx context.Context) (scanRoundStats, error) {
	pruneStatus, err := a.pruneExpiredScan(time.Now())
	if err != nil {
		return scanRoundStats{}, err
	}
	watch, err := a.readyScanWatchlist()
	if err != nil {
		return scanRoundStats{}, err
	}
	if len(watch) == 0 {
		a.addScanLog("warn", "scan_empty", "没有可扫描盘口，扫描自动停止", nil)
		a.stopScanRuntime(true, "没有可扫描盘口，扫描自动停止")
		return scanRoundStats{}, nil
	}
	a.setScanWatchlistCount(len(watch))
	stakeStats := a.stakePoller.PollOnce(ctx)
	if stakeStats.Error != "" {
		return scanRoundStats{}, errors.New(stakeStats.Error)
	}
	opps, err := a.store.Opportunities()
	if err != nil {
		return scanRoundStats{}, err
	}
	return scanRoundStats{
		Watchlist:        len(watch),
		Fixtures:         stakeStats.Fixtures,
		Changed:          stakeStats.Changed,
		Unavailable:      stakeStats.Unavailable,
		RemovedMatches:   pruneStatus.RemovedMatches,
		RemovedWatchlist: pruneStatus.RemovedWatchlist,
		Opportunities:    len(opps),
	}, nil
}

func (a *App) readyScanWatchlist() ([]WatchItem, error) {
	watch, err := a.store.Watchlist()
	if err != nil {
		return nil, err
	}
	live, err := a.store.LiveMarkets()
	if err != nil {
		return nil, err
	}
	return readyScanWatchItems(ApplyLiveMarkets(watch, live)), nil
}

func readyScanWatchItems(watch []WatchItem) []WatchItem {
	out := make([]WatchItem, 0, len(watch))
	for _, item := range watch {
		if item.ScanReady && item.Raybet != nil && item.Stake != nil {
			out = append(out, item)
		}
	}
	return out
}

func (a *App) syncScanTargets(watch []WatchItem) {
	ready := readyScanWatchItems(watch)
	a.setScanWatchlistCount(len(ready))
	if !a.isScanRunning() {
		a.raybetWSS.UpdateWatchlist(nil)
		a.stakePoller.SetWatchlist(nil)
		return
	}
	a.raybetWSS.UpdateWatchlist(ready)
	a.stakePoller.SetWatchlist(ready)
}

func (a *App) isScanRunning() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.scanRunning
}

func (a *App) setScanWatchlistCount(count int) {
	a.mu.Lock()
	a.scanWatchlistCount = count
	a.mu.Unlock()
}

func (a *App) setScanLastError(message string) {
	a.mu.Lock()
	a.scanLastError = message
	a.mu.Unlock()
}

func (a *App) addScanLog(level, kind, message string, data map[string]any) {
	if a.scanLogs == nil {
		return
	}
	entry := a.scanLogs.Add(ScanLog{
		At:      time.Now(),
		Level:   level,
		Type:    kind,
		Message: message,
		Data:    data,
	})
	a.events.Publish("scan_log", entry)
}

func (a *App) addMarketScanLog(level, kind, message string, market RawMarket, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	if market.Odds > 0 {
		data["odds"] = fmt.Sprintf("%.3f", market.Odds)
	}
	entry := ScanLog{
		At:              time.Now(),
		Level:           level,
		Type:            kind,
		Provider:        market.Provider,
		ProviderMatchID: market.ProviderMatchID,
		RuntimeRef:      market.RuntimeRef,
		Message:         message,
		Data:            data,
	}
	if a.scanLogs == nil {
		return
	}
	entry = a.scanLogs.Add(entry)
	a.events.Publish("scan_log", entry)
}
