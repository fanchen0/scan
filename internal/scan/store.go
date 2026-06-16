package scan

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type Store struct {
	db *sql.DB
}

const (
	oddsUpdateEventRetention    = 5000
	oddsUpdateEventCleanupEvery = 100
)

type RawPruneStatus struct {
	RemovedMatches    int
	RemovedMarkets    int
	RemovedLiveOdds   int
	RemovedOddsEvents int
}

func OpenStore(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", path+"?_busy_timeout=5000&_journal_mode=WAL")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(`PRAGMA wal_autocheckpoint=1000; PRAGMA journal_size_limit=33554432;`); err != nil {
		_ = db.Close()
		return nil, err
	}
	s := &Store{db: db}
	if err := s.init(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) init() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS standard_assets (
  id INTEGER PRIMARY KEY CHECK (id=1),
  schema_version TEXT NOT NULL,
  generated_at TEXT,
  ready_for_scan INTEGER NOT NULL,
  payload_json TEXT NOT NULL,
  loaded_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS raw_matches (
  provider TEXT NOT NULL,
  provider_match_id TEXT NOT NULL,
  game_type TEXT NOT NULL,
  payload_json TEXT NOT NULL,
  collected_at TEXT NOT NULL,
  PRIMARY KEY(provider, provider_match_id)
);
CREATE TABLE IF NOT EXISTS raw_markets (
  provider TEXT NOT NULL,
  provider_match_id TEXT NOT NULL,
  runtime_ref TEXT NOT NULL,
  game_type TEXT NOT NULL,
  standard_market_option_id INTEGER DEFAULT 0,
  payload_json TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY(provider, provider_match_id, runtime_ref)
);
CREATE TABLE IF NOT EXISTS matched_events (
  id TEXT PRIMARY KEY,
  payload_json TEXT NOT NULL,
  rebuilt_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS watchlist (
  id TEXT PRIMARY KEY,
  matched_event_id TEXT NOT NULL,
  payload_json TEXT NOT NULL,
  rebuilt_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS live_odds (
  provider TEXT NOT NULL,
  provider_match_id TEXT NOT NULL,
  runtime_ref TEXT NOT NULL,
  odds REAL NOT NULL,
  available INTEGER NOT NULL,
  payload_json TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY(provider, provider_match_id, runtime_ref)
);
CREATE TABLE IF NOT EXISTS opportunities (
  id TEXT PRIMARY KEY,
  payload_json TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS odds_update_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  provider TEXT NOT NULL,
  source TEXT NOT NULL,
  provider_match_id TEXT NOT NULL,
  runtime_ref TEXT NOT NULL,
  odds REAL NOT NULL,
  status TEXT,
  watchlist_hit INTEGER NOT NULL,
  changed INTEGER NOT NULL,
  raw_market_found INTEGER NOT NULL,
  live_odds_saved INTEGER NOT NULL,
  payload_json TEXT NOT NULL,
  received_at TEXT NOT NULL
);
`)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
UPDATE odds_update_events
SET payload_json=json_set(payload_json, '$.opportunity_recalculated', json('true'))
WHERE json_type(payload_json, '$.opportunity_recalculated')='integer'
  AND json_extract(payload_json, '$.opportunity_recalculated')=1;
UPDATE odds_update_events
SET payload_json=json_set(payload_json, '$.opportunity_recalculated', json('false'))
WHERE json_type(payload_json, '$.opportunity_recalculated')='integer'
  AND json_extract(payload_json, '$.opportunity_recalculated')=0;
`)
	return err
}

func (s *Store) SaveAssets(snapshot ExportSnapshot) error {
	body, _ := json.Marshal(snapshot)
	_, err := s.db.Exec(`
INSERT INTO standard_assets(id, schema_version, generated_at, ready_for_scan, payload_json, loaded_at)
VALUES(1, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET schema_version=excluded.schema_version, generated_at=excluded.generated_at,
ready_for_scan=excluded.ready_for_scan, payload_json=excluded.payload_json, loaded_at=excluded.loaded_at`,
		snapshot.SchemaVersion, snapshot.GeneratedAt, boolInt(snapshot.ReadyForScan), string(body), time.Now().Format(time.RFC3339))
	return err
}

func (s *Store) ReplaceRaw(matches []RawMatch) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM raw_matches; DELETE FROM raw_markets; DELETE FROM live_odds; DELETE FROM matched_events; DELETE FROM watchlist; DELETE FROM opportunities;`); err != nil {
		return err
	}
	now := time.Now().Format(time.RFC3339)
	seenMatches := map[string]bool{}
	seenMarkets := map[string]bool{}
	for _, match := range matches {
		matchKey := match.Provider + "::" + match.ProviderMatchID
		if seenMatches[matchKey] {
			continue
		}
		seenMatches[matchKey] = true
		matchBody, _ := json.Marshal(match)
		if _, err := tx.Exec(`INSERT INTO raw_matches(provider, provider_match_id, game_type, payload_json, collected_at) VALUES(?,?,?,?,?)`,
			match.Provider, match.ProviderMatchID, match.GameType, string(matchBody), now); err != nil {
			return err
		}
		for _, market := range match.Markets {
			marketKey := match.Provider + "::" + match.ProviderMatchID + "::" + market.RuntimeRef
			if seenMarkets[marketKey] {
				continue
			}
			seenMarkets[marketKey] = true
			market.UpdatedAt = time.Now()
			body, _ := json.Marshal(market)
			if _, err := tx.Exec(`INSERT INTO raw_markets(provider, provider_match_id, runtime_ref, game_type, standard_market_option_id, payload_json, updated_at) VALUES(?,?,?,?,?,?,?)`,
				market.Provider, market.ProviderMatchID, market.RuntimeRef, market.GameType, market.StandardMarketOptionID, string(body), now); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (s *Store) RawMatches() ([]RawMatch, error) {
	rows, err := s.db.Query(`SELECT payload_json FROM raw_matches ORDER BY game_type, provider, provider_match_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RawMatch
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		var item RawMatch
		if err := json.Unmarshal([]byte(body), &item); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) RawMarkets(provider, matchID string) ([]RawMarket, error) {
	rows, err := s.db.Query(`SELECT payload_json FROM raw_markets WHERE provider=? AND provider_match_id=? ORDER BY runtime_ref`, provider, matchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RawMarket
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		var item RawMarket
		if err := json.Unmarshal([]byte(body), &item); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) RawMarket(provider, matchID, runtimeRef string) (RawMarket, bool, error) {
	var body string
	err := s.db.QueryRow(`SELECT payload_json FROM raw_markets WHERE provider=? AND provider_match_id=? AND runtime_ref=?`, provider, matchID, runtimeRef).Scan(&body)
	if err == sql.ErrNoRows {
		return RawMarket{}, false, nil
	}
	if err != nil {
		return RawMarket{}, false, err
	}
	var item RawMarket
	if err := json.Unmarshal([]byte(body), &item); err != nil {
		return RawMarket{}, false, err
	}
	return item, true, nil
}

func (s *Store) PruneExpiredRawMatches(now time.Time, startBuffer time.Duration) (RawPruneStatus, error) {
	rows, err := s.db.Query(`SELECT provider, provider_match_id, payload_json FROM raw_matches`)
	if err != nil {
		return RawPruneStatus{}, err
	}
	type expiredMatch struct {
		provider string
		matchID  string
	}
	var expired []expiredMatch
	for rows.Next() {
		var provider, matchID, body string
		if err := rows.Scan(&provider, &matchID, &body); err != nil {
			rows.Close()
			return RawPruneStatus{}, err
		}
		var match RawMatch
		if err := json.Unmarshal([]byte(body), &match); err != nil {
			rows.Close()
			return RawPruneStatus{}, err
		}
		if !isRawMatchPrematch(match, now, startBuffer) {
			expired = append(expired, expiredMatch{provider: provider, matchID: matchID})
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return RawPruneStatus{}, err
	}
	if err := rows.Close(); err != nil {
		return RawPruneStatus{}, err
	}
	if len(expired) == 0 {
		return RawPruneStatus{}, nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return RawPruneStatus{}, err
	}
	defer tx.Rollback()
	status := RawPruneStatus{}
	for _, match := range expired {
		if n, err := execAffected(tx, `DELETE FROM raw_markets WHERE provider=? AND provider_match_id=?`, match.provider, match.matchID); err != nil {
			return RawPruneStatus{}, err
		} else {
			status.RemovedMarkets += n
		}
		if n, err := execAffected(tx, `DELETE FROM live_odds WHERE provider=? AND provider_match_id=?`, match.provider, match.matchID); err != nil {
			return RawPruneStatus{}, err
		} else {
			status.RemovedLiveOdds += n
		}
		if n, err := execAffected(tx, `DELETE FROM odds_update_events WHERE provider=? AND provider_match_id=?`, match.provider, match.matchID); err != nil {
			return RawPruneStatus{}, err
		} else {
			status.RemovedOddsEvents += n
		}
		if n, err := execAffected(tx, `DELETE FROM raw_matches WHERE provider=? AND provider_match_id=?`, match.provider, match.matchID); err != nil {
			return RawPruneStatus{}, err
		} else {
			status.RemovedMatches += n
		}
	}
	return status, tx.Commit()
}

func (s *Store) ReplaceScan(events []MatchedEvent, watch []WatchItem, opportunities []Opportunity) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM matched_events; DELETE FROM watchlist; DELETE FROM opportunities;`); err != nil {
		return err
	}
	nowTime := time.Now()
	now := nowTime.Format(time.RFC3339)
	applyOpportunityFirstSeen(opportunities, nil, nowTime)
	for _, item := range events {
		body, _ := json.Marshal(item)
		if _, err := tx.Exec(`INSERT INTO matched_events(id, payload_json, rebuilt_at) VALUES(?,?,?)`, item.ID, string(body), now); err != nil {
			return err
		}
	}
	for _, item := range watch {
		body, _ := json.Marshal(item)
		if _, err := tx.Exec(`INSERT INTO watchlist(id, matched_event_id, payload_json, rebuilt_at) VALUES(?,?,?,?)`, item.ID, item.MatchedEventID, string(body), now); err != nil {
			return err
		}
	}
	for _, item := range opportunities {
		body, _ := json.Marshal(item)
		if _, err := tx.Exec(`INSERT INTO opportunities(id, payload_json, updated_at) VALUES(?,?,?)`, item.ID, string(body), now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ReplaceOpportunities(opportunities []Opportunity) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	firstSeen, err := opportunityFirstSeenMap(tx)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM opportunities;`); err != nil {
		return err
	}
	nowTime := time.Now()
	now := nowTime.Format(time.RFC3339)
	applyOpportunityFirstSeen(opportunities, firstSeen, nowTime)
	for _, item := range opportunities {
		body, _ := json.Marshal(item)
		if _, err := tx.Exec(`INSERT INTO opportunities(id, payload_json, updated_at) VALUES(?,?,?)`, item.ID, string(body), now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) UpdateRuntimeScan(watch []WatchItem, opportunities []Opportunity) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	firstSeen, err := opportunityFirstSeenMap(tx)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM watchlist; DELETE FROM opportunities;`); err != nil {
		return err
	}
	nowTime := time.Now()
	now := nowTime.Format(time.RFC3339)
	applyOpportunityFirstSeen(opportunities, firstSeen, nowTime)
	for _, item := range watch {
		body, _ := json.Marshal(item)
		if _, err := tx.Exec(`INSERT INTO watchlist(id, matched_event_id, payload_json, rebuilt_at) VALUES(?,?,?,?)`, item.ID, item.MatchedEventID, string(body), now); err != nil {
			return err
		}
	}
	for _, item := range opportunities {
		body, _ := json.Marshal(item)
		if _, err := tx.Exec(`INSERT INTO opportunities(id, payload_json, updated_at) VALUES(?,?,?)`, item.ID, string(body), now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) MatchedEvents() ([]MatchedEvent, error) {
	var out []MatchedEvent
	err := s.selectJSON(`SELECT payload_json FROM matched_events ORDER BY id`, &out)
	return out, err
}

func (s *Store) Watchlist() ([]WatchItem, error) {
	var out []WatchItem
	err := s.selectJSON(`SELECT payload_json FROM watchlist ORDER BY matched_event_id, id`, &out)
	return out, err
}

func (s *Store) Opportunities() ([]Opportunity, error) {
	var out []Opportunity
	err := s.selectJSON(`SELECT payload_json FROM opportunities ORDER BY COALESCE(NULLIF(json_extract(payload_json, '$.first_seen_at'), ''), updated_at), id`, &out)
	return out, err
}

func (s *Store) ApplyOpportunityFirstSeen(opportunities []Opportunity) ([]Opportunity, error) {
	firstSeen, err := opportunityFirstSeenMap(s.db)
	if err != nil {
		return nil, err
	}
	applyOpportunityFirstSeen(opportunities, firstSeen, time.Now())
	return opportunities, nil
}

type opportunityQueryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

func opportunityFirstSeenMap(q opportunityQueryer) (map[string]time.Time, error) {
	rows, err := q.Query(`SELECT payload_json FROM opportunities`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]time.Time{}
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		var item Opportunity
		if err := json.Unmarshal([]byte(body), &item); err != nil {
			continue
		}
		seen := item.FirstSeenAt
		if seen.IsZero() {
			seen = item.UpdatedAt
		}
		if item.ID != "" && !seen.IsZero() {
			result[item.ID] = seen
		}
	}
	return result, rows.Err()
}

func applyOpportunityFirstSeen(opportunities []Opportunity, firstSeen map[string]time.Time, now time.Time) {
	for i := range opportunities {
		if opportunities[i].FirstSeenAt.IsZero() {
			if firstSeen != nil {
				if seen := firstSeen[opportunities[i].ID]; !seen.IsZero() {
					opportunities[i].FirstSeenAt = seen
				}
			}
			if opportunities[i].FirstSeenAt.IsZero() {
				opportunities[i].FirstSeenAt = now.Add(time.Duration(i) * time.Nanosecond)
			}
		}
		opportunities[i].UpdatedAt = now
	}
	sort.SliceStable(opportunities, func(i, j int) bool {
		if opportunities[i].FirstSeenAt.Equal(opportunities[j].FirstSeenAt) {
			return opportunities[i].ID < opportunities[j].ID
		}
		return opportunities[i].FirstSeenAt.Before(opportunities[j].FirstSeenAt)
	})
}

func (s *Store) SaveLiveMarket(market RawMarket) error {
	market.UpdatedAt = time.Now()
	body, _ := json.Marshal(market)
	_, err := s.db.Exec(`
INSERT INTO live_odds(provider, provider_match_id, runtime_ref, odds, available, payload_json, updated_at)
VALUES(?,?,?,?,?,?,?)
ON CONFLICT(provider, provider_match_id, runtime_ref) DO UPDATE SET odds=excluded.odds, available=excluded.available, payload_json=excluded.payload_json, updated_at=excluded.updated_at`,
		market.Provider, market.ProviderMatchID, market.RuntimeRef, market.Odds, boolInt(market.Available), string(body), market.UpdatedAt.Format(time.RFC3339))
	return err
}

func (s *Store) SaveOddsUpdateEvent(event OddsUpdateEvent) error {
	if event.ReceivedAt.IsZero() {
		event.ReceivedAt = time.Now()
	}
	body, _ := json.Marshal(event)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`
INSERT INTO odds_update_events(provider, source, provider_match_id, runtime_ref, odds, status, watchlist_hit, changed, raw_market_found, live_odds_saved, payload_json, received_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		event.Provider, event.Source, event.ProviderMatchID, event.RuntimeRef, event.Odds, event.Status, boolInt(event.WatchlistHit), boolInt(event.Changed), boolInt(event.RawMarketFound), boolInt(event.LiveOddsSaved), string(body), event.ReceivedAt.Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	if id, err := result.LastInsertId(); err == nil && id > oddsUpdateEventRetention && id%oddsUpdateEventCleanupEvery == 0 {
		if _, err := tx.Exec(`DELETE FROM odds_update_events WHERE id NOT IN (SELECT id FROM odds_update_events ORDER BY id DESC LIMIT ?)`, oddsUpdateEventRetention); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) MarkRecentOddsUpdateSaved(provider, matchID, runtimeRef, lastUpdate string, opportunityRecalculated bool) error {
	whereLastUpdate := ``
	recalculatedJSON := "false"
	if opportunityRecalculated {
		recalculatedJSON = "true"
	}
	args := []any{recalculatedJSON, provider, matchID, runtimeRef}
	if lastUpdate != "" {
		whereLastUpdate = ` AND json_extract(payload_json, '$.last_update')=?`
		args = append(args, lastUpdate)
	}
	query := `
UPDATE odds_update_events
SET live_odds_saved=1,
    payload_json=json_set(payload_json, '$.live_odds_saved', json('true'), '$.opportunity_recalculated', json(?))
WHERE id=(
  SELECT id FROM odds_update_events
  WHERE provider=? AND provider_match_id=? AND runtime_ref=?` + whereLastUpdate + `
  ORDER BY id DESC LIMIT 1
)`
	_, err := s.db.Exec(query, args...)
	return err
}

func (s *Store) RecentOddsUpdateEvents(limit int, provider, matchID string, watchlistOnly bool) ([]OddsUpdateEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	query := `SELECT id, payload_json, live_odds_saved FROM odds_update_events WHERE 1=1`
	var args []any
	if provider != "" {
		query += ` AND provider=?`
		args = append(args, provider)
	}
	if matchID != "" {
		query += ` AND provider_match_id=?`
		args = append(args, matchID)
	}
	if watchlistOnly {
		query += ` AND watchlist_hit=1`
	}
	query += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OddsUpdateEvent
	for rows.Next() {
		var id int64
		var body string
		var liveSaved int
		if err := rows.Scan(&id, &body, &liveSaved); err != nil {
			return nil, err
		}
		var item OddsUpdateEvent
		if err := json.Unmarshal([]byte(body), &item); err != nil {
			return nil, err
		}
		item.ID = id
		item.LiveOddsSaved = liveSaved == 1
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) LiveMarkets() (map[string]RawMarket, error) {
	rows, err := s.db.Query(`SELECT payload_json FROM live_odds`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]RawMarket{}
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		var item RawMarket
		if err := json.Unmarshal([]byte(body), &item); err != nil {
			return nil, err
		}
		result[liveMarketKey(item.Provider, item.ProviderMatchID, item.RuntimeRef)] = item
	}
	return result, rows.Err()
}

func (s *Store) Counts() (map[string]int, error) {
	result := map[string]int{}
	for key, table := range map[string]string{
		"raw_matches": "raw_matches", "raw_markets": "raw_markets", "live_odds": "live_odds", "matched_events": "matched_events", "watchlist": "watchlist", "opportunities": "opportunities",
	} {
		var count int
		if err := s.db.QueryRow(fmt.Sprintf(`SELECT COUNT(*) FROM %s`, table)).Scan(&count); err != nil {
			return nil, err
		}
		result[key] = count
	}
	return result, nil
}

func (s *Store) RuntimeStats() (map[string]ProviderRuntimeStats, error) {
	result := map[string]ProviderRuntimeStats{
		"raybet": {},
		"stake":  {},
	}
	if err := s.fillProviderCounts(result, `SELECT provider, COUNT(*) FROM raw_matches GROUP BY provider`, "matches"); err != nil {
		return nil, err
	}
	if err := s.fillProviderCounts(result, `SELECT provider, COUNT(*) FROM raw_markets GROUP BY provider`, "markets"); err != nil {
		return nil, err
	}
	if err := s.fillProviderCounts(result, `SELECT provider, COUNT(*) FROM live_odds GROUP BY provider`, "live_odds"); err != nil {
		return nil, err
	}
	if err := s.fillProviderCounts(result, `SELECT provider, COUNT(*) FROM live_odds WHERE available=1 GROUP BY provider`, "available_odds"); err != nil {
		return nil, err
	}
	watch, err := s.Watchlist()
	if err != nil {
		return nil, err
	}
	for _, item := range watch {
		if item.Raybet != nil {
			stats := result["raybet"]
			stats.WatchItems++
			result["raybet"] = stats
		}
		if item.Stake != nil {
			stats := result["stake"]
			stats.WatchItems++
			result["stake"] = stats
		}
	}
	return result, nil
}

func (s *Store) fillProviderCounts(result map[string]ProviderRuntimeStats, query string, field string) error {
	rows, err := s.db.Query(query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var provider string
		var count int
		if err := rows.Scan(&provider, &count); err != nil {
			return err
		}
		stats := result[provider]
		switch field {
		case "matches":
			stats.Matches = count
		case "markets":
			stats.Markets = count
		case "live_odds":
			stats.LiveOdds = count
		case "available_odds":
			stats.AvailableOdds = count
		}
		result[provider] = stats
	}
	return rows.Err()
}

func liveMarketKey(provider, matchID, runtimeRef string) string {
	return provider + "::" + matchID + "::" + runtimeRef
}

func (s *Store) selectJSON(query string, dest any) error {
	rows, err := s.db.Query(query)
	if err != nil {
		return err
	}
	defer rows.Close()
	switch out := dest.(type) {
	case *[]MatchedEvent:
		for rows.Next() {
			var body string
			if err := rows.Scan(&body); err != nil {
				return err
			}
			var item MatchedEvent
			if err := json.Unmarshal([]byte(body), &item); err != nil {
				return err
			}
			*out = append(*out, item)
		}
	case *[]WatchItem:
		for rows.Next() {
			var body string
			if err := rows.Scan(&body); err != nil {
				return err
			}
			var item WatchItem
			if err := json.Unmarshal([]byte(body), &item); err != nil {
				return err
			}
			*out = append(*out, item)
		}
	case *[]Opportunity:
		for rows.Next() {
			var body string
			if err := rows.Scan(&body); err != nil {
				return err
			}
			var item Opportunity
			if err := json.Unmarshal([]byte(body), &item); err != nil {
				return err
			}
			*out = append(*out, item)
		}
	}
	return rows.Err()
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func execAffected(tx *sql.Tx, query string, args ...any) (int, error) {
	result, err := tx.Exec(query, args...)
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(n), nil
}
