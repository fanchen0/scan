package scan

import (
	"context"
	"errors"
	"log"
	"net/http"
	"sync"
	"time"
)

type App struct {
	cfg         Config
	store       *Store
	assets      *AssetIndex
	collector   Collector
	raybetWSS   *RaybetWSSClient
	stakePoller *StakePoller
	server      *http.Server
	events      *EventHub
	mu          sync.RWMutex
	lastCollect time.Time
	lastRebuild time.Time
	lastError   string
}

func NewApp(cfg Config) (*App, error) {
	store, err := OpenStore(cfg.DBPath)
	if err != nil {
		return nil, err
	}
	app := &App{
		cfg:    cfg,
		store:  store,
		events: NewEventHub(),
	}
	app.collector = NewCollector(cfg)
	app.raybetWSS = NewRaybetWSSClient(cfg, store, app.events)
	app.stakePoller = NewStakePoller(cfg, app.collector, store, app.events)
	return app, nil
}

func (a *App) Close() error {
	if a.raybetWSS != nil {
		a.raybetWSS.Stop()
	}
	if a.stakePoller != nil {
		a.stakePoller.Stop()
	}
	return a.store.Close()
}

func (a *App) Start(ctx context.Context) error {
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

func (a *App) Shutdown(ctx context.Context) error {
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

func (a *App) Collect(ctx context.Context) error {
	matches, err := a.collector.Collect(ctx, a.assets)
	if err != nil {
		a.setError(err)
		return err
	}
	if err := a.store.ReplaceRaw(matches); err != nil {
		a.setError(err)
		return err
	}
	a.mu.Lock()
	a.lastCollect = time.Now()
	a.lastError = ""
	a.mu.Unlock()
	a.events.Publish("collect", map[string]any{"matches": len(matches)})
	return nil
}

func (a *App) RebuildScan(ctx context.Context) error {
	a.mu.RLock()
	assets := a.assets
	a.mu.RUnlock()
	if assets == nil {
		return errors.New("standard assets not loaded")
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
	a.mu.Lock()
	a.lastRebuild = time.Now()
	a.lastError = ""
	a.mu.Unlock()
	a.events.Publish("scan", map[string]any{"matches": len(events), "watchlist": len(watch), "opportunities": len(opportunities)})
	a.raybetWSS.UpdateWatchlist(watch)
	a.stakePoller.UpdateWatchlist(watch)
	return nil
}

func (a *App) Status() Status {
	counts, _ := a.store.Counts()
	a.mu.RLock()
	defer a.mu.RUnlock()
	status := Status{
		OK:                a.lastError == "",
		Addr:              a.cfg.Addr,
		DBPath:            a.cfg.DBPath,
		ExportJSONPath:    a.cfg.ExportJSONPath,
		RaybetWSS:         a.raybetWSS.Status(),
		StakeAPI:          a.stakePoller.Status(),
		LastCollectAt:     a.lastCollect,
		LastRebuildAt:     a.lastRebuild,
		RawMatchCount:     counts["raw_matches"],
		MatchedEventCount: counts["matched_events"],
		WatchlistCount:    counts["watchlist"],
		OpportunityCount:  counts["opportunities"],
		LastError:         a.lastError,
	}
	if a.assets != nil {
		status.AssetsLoaded = true
		status.AssetGeneratedAt = a.assets.Snapshot.GeneratedAt
		status.AssetReadyForScan = a.assets.Snapshot.ReadyForScan
	}
	return status
}

func (a *App) setError(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		a.lastError = err.Error()
	}
}
