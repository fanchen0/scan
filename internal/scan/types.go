package scan

import (
	"encoding/json"
	"time"
)

type ExportSnapshot struct {
	SchemaVersion       string       `json:"schema_version"`
	ExportMode          string       `json:"export_mode"`
	GameType            string       `json:"game_type"`
	GeneratedAt         string       `json:"generated_at"`
	ReadyForScan        bool         `json:"ready_for_scan"`
	BlockingMissing     []string     `json:"blocking_missing"`
	CompleteOptionCount int          `json:"complete_option_count"`
	HedgeGroupCount     int          `json:"hedge_group_count"`
	Tables              ExportTables `json:"tables"`
}

type ExportTables struct {
	StandardTeams             []StandardTeam             `json:"standard_teams"`
	ProviderTeamMappings      []ProviderTeamMapping      `json:"provider_team_mappings"`
	StandardMarkets           []StandardMarket           `json:"standard_markets"`
	StandardMarketOptions     []StandardMarketOption     `json:"standard_market_options"`
	ProviderSignatureMappings []ProviderSignatureMapping `json:"provider_signature_mappings"`
	StandardHedgeGroups       []StandardHedgeGroup       `json:"standard_hedge_groups"`
}

type StandardTeam struct {
	ID          int64  `json:"id"`
	GameType    string `json:"game_type"`
	DisplayName string `json:"display_name"`
}

type ProviderTeamMapping struct {
	ID                int64  `json:"id"`
	Provider          string `json:"provider"`
	GameType          string `json:"game_type"`
	ProviderTeamKey   string `json:"provider_team_key"`
	ProviderTeamID    string `json:"provider_team_id"`
	ProviderTeamName  string `json:"provider_team_name"`
	ProviderTeamAlias string `json:"provider_team_alias"`
	StandardTeamID    int64  `json:"standard_team_id"`
	StandardTeamName  string `json:"standard_team_name"`
	Status            string `json:"status"`
}

type StandardMarket struct {
	ID           int64  `json:"id"`
	GameType     string `json:"game_type"`
	ScopePattern string `json:"scope_pattern"`
	MarketKey    string `json:"market_key"`
	DisplayName  string `json:"display_name"`
	BetType      string `json:"bet_type"`
	SubjectType  string `json:"subject_type"`
	LinePolicy   string `json:"line_policy"`
}

type StandardMarketOption struct {
	ID               int64  `json:"id"`
	StandardMarketID int64  `json:"standard_market_id"`
	OptionKind       string `json:"option_kind"`
	OptionValue      string `json:"option_value"`
	DisplayName      string `json:"display_name"`
}

type ProviderSignatureMapping struct {
	ID                     int64                 `json:"id"`
	Provider               string                `json:"provider"`
	GameType               string                `json:"game_type"`
	RawScopeSignature      string                `json:"raw_scope_signature"`
	RawMarketSignature     string                `json:"raw_market_signature"`
	RawOptionSignature     string                `json:"raw_option_signature"`
	CustomScopeKey         string                `json:"custom_scope_key"`
	CustomMarketKey        string                `json:"custom_market_key"`
	CustomOptionKey        string                `json:"custom_option_key"`
	StandardMarketID       int64                 `json:"standard_market_id"`
	StandardMarketOptionID int64                 `json:"standard_market_option_id"`
	SampleRawJSON          json.RawMessage       `json:"sample_raw_json"`
	Status                 string                `json:"status"`
	Market                 *StandardMarket       `json:"-"`
	Option                 *StandardMarketOption `json:"-"`
}

type StandardHedgeGroup struct {
	ID          int64  `json:"id"`
	GameType    string `json:"game_type"`
	Name        string `json:"name"`
	OptionAID   int64  `json:"option_a_id"`
	OptionBID   int64  `json:"option_b_id"`
	HedgePolicy string `json:"hedge_policy"`
	Status      string `json:"status"`
}

type RawMatch struct {
	Provider        string      `json:"provider"`
	ProviderMatchID string      `json:"provider_match_id"`
	GameType        string      `json:"game_type"`
	LeagueID        string      `json:"league_id"`
	LeagueName      string      `json:"league_name"`
	LeagueAlias     string      `json:"league_alias"`
	MatchName       string      `json:"match_name"`
	StartTime       time.Time   `json:"start_time"`
	Status          string      `json:"status"`
	RawStatus       string      `json:"raw_status"`
	Teams           []RawTeam   `json:"teams"`
	Markets         []RawMarket `json:"markets,omitempty"`
}

type RawTeam struct {
	Provider        string `json:"provider"`
	GameType        string `json:"game_type"`
	ProviderTeamKey string `json:"provider_team_key"`
	ProviderTeamID  string `json:"provider_team_id"`
	Name            string `json:"name"`
	Alias           string `json:"alias"`
	Position        int    `json:"position"`
	StandardTeamID  int64  `json:"standard_team_id,omitempty"`
	StandardName    string `json:"standard_name,omitempty"`
}

type RawMarket struct {
	Provider               string    `json:"provider"`
	ProviderMatchID        string    `json:"provider_match_id"`
	GameType               string    `json:"game_type"`
	RuntimeRef             string    `json:"runtime_ref"`
	DisplayMarket          string    `json:"display_market"`
	RawScopeSignature      string    `json:"raw_scope_signature"`
	RawMarketSignature     string    `json:"raw_market_signature"`
	RawOptionSignature     string    `json:"raw_option_signature"`
	ScopeInstanceKey       string    `json:"scope_instance_key"`
	LineKey                string    `json:"line_key"`
	SelectionKey           string    `json:"selection_key"`
	Odds                   float64   `json:"odds"`
	Available              bool      `json:"available"`
	Status                 string    `json:"status"`
	MarketUUID             string    `json:"market_uuid,omitempty"`
	OutcomeUUID            string    `json:"outcome_uuid,omitempty"`
	Specifiers             string    `json:"specifiers,omitempty"`
	OptionProviderTeamKey  string    `json:"option_provider_team_key,omitempty"`
	OptionProviderTeamName string    `json:"option_provider_team_name,omitempty"`
	OptionStandardTeamID   int64     `json:"option_standard_team_id,omitempty"`
	OptionStandardTeamName string    `json:"option_standard_team_name,omitempty"`
	UpdatedAt              time.Time `json:"updated_at"`
	MappingID              int64     `json:"mapping_id,omitempty"`
	StandardMarketID       int64     `json:"standard_market_id,omitempty"`
	StandardMarketOptionID int64     `json:"standard_market_option_id,omitempty"`
	StandardLabel          string    `json:"standard_label,omitempty"`
}

type MatchedEvent struct {
	ID                string    `json:"id"`
	GameType          string    `json:"game_type"`
	RaybetMatchID     string    `json:"raybet_match_id"`
	StakeFixtureID    string    `json:"stake_fixture_id"`
	RaybetMatchName   string    `json:"raybet_match_name"`
	StakeMatchName    string    `json:"stake_match_name"`
	RaybetLeague      string    `json:"raybet_league"`
	StakeLeague       string    `json:"stake_league"`
	RaybetStartTime   time.Time `json:"raybet_start_time"`
	StakeStartTime    time.Time `json:"stake_start_time"`
	TimeDiffMinutes   int       `json:"time_diff_minutes"`
	OrderRelation     string    `json:"order_relation"`
	StandardTeamIDs   []int64   `json:"standard_team_ids"`
	StandardTeamNames []string  `json:"standard_team_names"`
	Risk              string    `json:"risk"`
}

type WatchItem struct {
	ID                     string     `json:"id"`
	MatchedEventID         string     `json:"matched_event_id"`
	GameType               string     `json:"game_type"`
	HedgeGroupID           int64      `json:"hedge_group_id"`
	HedgeGroupName         string     `json:"hedge_group_name"`
	StandardMarketOptionID int64      `json:"standard_market_option_id"`
	ScopeInstanceKey       string     `json:"scope_instance_key"`
	LineKey                string     `json:"line_key"`
	SelectionKey           string     `json:"selection_key"`
	Raybet                 *RawMarket `json:"raybet,omitempty"`
	Stake                  *RawMarket `json:"stake,omitempty"`
	ScanReady              bool       `json:"scan_ready"`
	Reason                 string     `json:"reason,omitempty"`
}

type Opportunity struct {
	ID               string    `json:"id"`
	MatchedEventID   string    `json:"matched_event_id"`
	GameType         string    `json:"game_type"`
	HedgeGroupID     int64     `json:"hedge_group_id"`
	HedgeGroupName   string    `json:"hedge_group_name"`
	ScopeInstanceKey string    `json:"scope_instance_key"`
	LineKey          string    `json:"line_key"`
	Orientation      string    `json:"orientation"`
	Raybet           RawMarket `json:"raybet"`
	Stake            RawMarket `json:"stake"`
	ImpliedSum       float64   `json:"implied_sum"`
	EdgePct          float64   `json:"edge_pct"`
	IsOpportunity    bool      `json:"opportunity"`
	Bankroll         float64   `json:"bankroll"`
	RaybetStake      float64   `json:"raybet_stake"`
	StakeStake       float64   `json:"stake_stake"`
	ExpectedReturn   float64   `json:"expected_return"`
	ExpectedProfit   float64   `json:"expected_profit"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type Status struct {
	OK                bool      `json:"ok"`
	Addr              string    `json:"addr"`
	DBPath            string    `json:"db_path"`
	ExportJSONPath    string    `json:"export_json_path"`
	AssetsLoaded      bool      `json:"assets_loaded"`
	AssetGeneratedAt  string    `json:"asset_generated_at"`
	AssetReadyForScan bool      `json:"asset_ready_for_scan"`
	RaybetWSS         string    `json:"raybet_wss"`
	StakeAPI          string    `json:"stake_api"`
	LastCollectAt     time.Time `json:"last_collect_at,omitempty"`
	LastRebuildAt     time.Time `json:"last_rebuild_at,omitempty"`
	RawMatchCount     int       `json:"raw_match_count"`
	MatchedEventCount int       `json:"matched_event_count"`
	WatchlistCount    int       `json:"watchlist_count"`
	OpportunityCount  int       `json:"opportunity_count"`
	LastError         string    `json:"last_error,omitempty"`
}
