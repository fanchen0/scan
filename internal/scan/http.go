package scan

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/status", a.handleStatus)
	mux.HandleFunc("/api/assets/reload", a.handleReloadAssets)
	mux.HandleFunc("/api/collect", a.handleCollect)
	mux.HandleFunc("/api/scan/rebuild", a.handleRebuild)
	mux.HandleFunc("/api/matches", a.handleMatches)
	mux.HandleFunc("/api/watchlist", a.handleWatchlist)
	mux.HandleFunc("/api/opportunities", a.handleOpportunities)
	mux.HandleFunc("/api/events", func(w http.ResponseWriter, r *http.Request) { writeSSE(w, r, a.events) })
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
	if err := a.RebuildScan(r.Context()); err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "status": a.Status()}, http.StatusOK)
}

func (a *App) handleMatches(w http.ResponseWriter, r *http.Request) {
	items, err := a.store.MatchedEvents()
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"matches": items}, http.StatusOK)
}

func (a *App) handleWatchlist(w http.ResponseWriter, r *http.Request) {
	items, err := a.store.Watchlist()
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"watchlist": items}, http.StatusOK)
}

func (a *App) handleOpportunities(w http.ResponseWriter, r *http.Request) {
	items, err := a.store.Opportunities()
	if err != nil {
		writeJSON(w, map[string]string{"error": err.Error()}, http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"opportunities": items}, http.StatusOK)
}

func (a *App) handleStatic(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/")
	if path == "" {
		path = "index.html"
	}
	path = filepath.Clean(path)
	if strings.HasPrefix(path, "..") {
		http.NotFound(w, r)
		return
	}
	fullPath := filepath.Join("web", path)
	if _, err := os.Stat(fullPath); err != nil {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, fullPath)
}

func writeJSON(w http.ResponseWriter, payload any, status int) {
	body, _ := json.MarshalIndent(payload, "", "  ")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
