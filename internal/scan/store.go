package scan

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type Store struct {
	db *sql.DB
}

func OpenStore(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", path+"?_busy_timeout=5000&_journal_mode=WAL")
	if err != nil {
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
	if _, err := tx.Exec(`DELETE FROM raw_matches; DELETE FROM raw_markets; DELETE FROM live_odds; DELETE FROM opportunities;`); err != nil {
		return err
	}
	now := time.Now().Format(time.RFC3339)
	for _, match := range matches {
		matchBody, _ := json.Marshal(match)
		if _, err := tx.Exec(`INSERT INTO raw_matches(provider, provider_match_id, game_type, payload_json, collected_at) VALUES(?,?,?,?,?)`,
			match.Provider, match.ProviderMatchID, match.GameType, string(matchBody), now); err != nil {
			return err
		}
		for _, market := range match.Markets {
			market.UpdatedAt = time.Now()
			body, _ := json.Marshal(market)
			if _, err := tx.Exec(`INSERT INTO raw_markets(provider, provider_match_id, runtime_ref, game_type, standard_market_option_id, payload_json, updated_at) VALUES(?,?,?,?,?,?,?)`,
				market.Provider, market.ProviderMatchID, market.RuntimeRef, market.GameType, market.StandardMarketOptionID, string(body), now); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO live_odds(provider, provider_match_id, runtime_ref, odds, available, payload_json, updated_at) VALUES(?,?,?,?,?,?,?)`,
				market.Provider, market.ProviderMatchID, market.RuntimeRef, market.Odds, boolInt(market.Available), string(body), now); err != nil {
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

func (s *Store) ReplaceScan(events []MatchedEvent, watch []WatchItem, opportunities []Opportunity) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM matched_events; DELETE FROM watchlist; DELETE FROM opportunities;`); err != nil {
		return err
	}
	now := time.Now().Format(time.RFC3339)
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
	err := s.selectJSON(`SELECT payload_json FROM opportunities ORDER BY json_extract(payload_json, '$.edge_pct') DESC`, &out)
	return out, err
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

func (s *Store) Counts() (map[string]int, error) {
	result := map[string]int{}
	for key, table := range map[string]string{
		"raw_matches": "raw_matches", "matched_events": "matched_events", "watchlist": "watchlist", "opportunities": "opportunities",
	} {
		var count int
		if err := s.db.QueryRow(fmt.Sprintf(`SELECT COUNT(*) FROM %s`, table)).Scan(&count); err != nil {
			return nil, err
		}
		result[key] = count
	}
	return result, nil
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
