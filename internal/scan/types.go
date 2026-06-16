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
	Provider               string      `json:"provider"`
	ProviderMatchID        string      `json:"provider_match_id"`
	ProviderMatchSlug      string      `json:"provider_match_slug,omitempty"`
	ProviderSportSlug      string      `json:"provider_sport_slug,omitempty"`
	ProviderCategorySlug   string      `json:"provider_category_slug,omitempty"`
	ProviderTournamentSlug string      `json:"provider_tournament_slug,omitempty"`
	ProviderURL            string      `json:"provider_url,omitempty"`
	StakeProvider          string      `json:"stake_provider,omitempty"`
	GameType               string      `json:"game_type"`
	LeagueID               string      `json:"league_id"`
	LeagueName             string      `json:"league_name"`
	LeagueAlias            string      `json:"league_alias"`
	MatchName              string      `json:"match_name"`
	StartTime              time.Time   `json:"start_time"`
	Status                 string      `json:"status"`
	RawStatus              string      `json:"raw_status"`
	Teams                  []RawTeam   `json:"teams"`
	Markets                []RawMarket `json:"markets,omitempty"`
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
	ProviderMatchSlug      string    `json:"provider_match_slug,omitempty"`
	ProviderSportSlug      string    `json:"provider_sport_slug,omitempty"`
	ProviderCategorySlug   string    `json:"provider_category_slug,omitempty"`
	ProviderTournamentSlug string    `json:"provider_tournament_slug,omitempty"`
	ProviderURL            string    `json:"provider_url,omitempty"`
	StakeProvider          string    `json:"stake_provider,omitempty"`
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
	MinStake               float64   `json:"min_stake,omitempty"`
	MaxStake               float64   `json:"max_stake,omitempty"`
	LimitCurrency          string    `json:"limit_currency,omitempty"`
	MarketUUID             string    `json:"market_uuid,omitempty"`
	OutcomeUUID            string    `json:"outcome_uuid,omitempty"`
	MarketExtID            string    `json:"market_ext_id,omitempty"`
	OutcomeExtID           string    `json:"outcome_ext_id,omitempty"`
	TemplateUUID           string    `json:"template_uuid,omitempty"`
	TemplateExtID          string    `json:"template_ext_id,omitempty"`
	TemplateName           string    `json:"template_name,omitempty"`
	Specifiers             string    `json:"specifiers,omitempty"`
	OptionProviderTeamKey  string    `json:"option_provider_team_key,omitempty"`
	OptionProviderTeamName string    `json:"option_provider_team_name,omitempty"`
	OptionStandardTeamID   int64     `json:"option_standard_team_id,omitempty"`
	OptionStandardTeamName string    `json:"option_standard_team_name,omitempty"`
	LastUpdate             string    `json:"last_update,omitempty"`
	UpdatedAt              time.Time `json:"updated_at"`
	MappingID              int64     `json:"mapping_id,omitempty"`
	StandardMarketID       int64     `json:"standard_market_id,omitempty"`
	StandardMarketOptionID int64     `json:"standard_market_option_id,omitempty"`
	StandardBetType        string    `json:"standard_bet_type,omitempty"`
	StandardLabel          string    `json:"standard_label,omitempty"`
}

type MatchedEvent struct {
	ID                  string    `json:"id"`
	GameType            string    `json:"game_type"`
	RaybetMatchID       string    `json:"raybet_match_id"`
	StakeFixtureID      string    `json:"stake_fixture_id"`
	StakeFixtureSlug    string    `json:"stake_fixture_slug,omitempty"`
	RaybetMatchName     string    `json:"raybet_match_name"`
	StakeMatchName      string    `json:"stake_match_name"`
	RaybetLeague        string    `json:"raybet_league"`
	StakeLeague         string    `json:"stake_league"`
	StakeLeagueAlias    string    `json:"stake_league_alias,omitempty"`
	StakeSportSlug      string    `json:"stake_sport_slug,omitempty"`
	StakeCategorySlug   string    `json:"stake_category_slug,omitempty"`
	StakeTournamentSlug string    `json:"stake_tournament_slug,omitempty"`
	StakeURL            string    `json:"stake_url,omitempty"`
	RaybetStartTime     time.Time `json:"raybet_start_time"`
	StakeStartTime      time.Time `json:"stake_start_time"`
	TimeDiffMinutes     int       `json:"time_diff_minutes"`
	OrderRelation       string    `json:"order_relation"`
	StandardTeamIDs     []int64   `json:"standard_team_ids"`
	StandardTeamNames   []string  `json:"standard_team_names"`
	Risk                string    `json:"risk"`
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
	SizingMode       string    `json:"sizing_mode"`
	SizingAmount     float64   `json:"sizing_amount"`
	TotalStake       float64   `json:"total_stake"`
	RaybetStake      float64   `json:"raybet_stake"`
	StakeStake       float64   `json:"stake_stake"`
	ExpectedReturn   float64   `json:"expected_return"`
	ExpectedProfit   float64   `json:"expected_profit"`
	FirstSeenAt      time.Time `json:"first_seen_at,omitempty"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type OddsUpdateEvent struct {
	ID                      int64     `json:"id,omitempty"`
	Provider                string    `json:"provider"`
	Source                  string    `json:"source"`
	ProviderMatchID         string    `json:"provider_match_id"`
	RuntimeRef              string    `json:"runtime_ref"`
	GameType                string    `json:"game_type,omitempty"`
	DisplayMarket           string    `json:"display_market,omitempty"`
	RawScopeSignature       string    `json:"raw_scope_signature,omitempty"`
	RawMarketSignature      string    `json:"raw_market_signature,omitempty"`
	RawOptionSignature      string    `json:"raw_option_signature,omitempty"`
	StandardMarketOptionID  int64     `json:"standard_market_option_id,omitempty"`
	StandardLabel           string    `json:"standard_label,omitempty"`
	Odds                    float64   `json:"odds"`
	PreviousOdds            float64   `json:"previous_odds,omitempty"`
	Status                  string    `json:"status,omitempty"`
	LastUpdate              string    `json:"last_update,omitempty"`
	WatchlistHit            bool      `json:"watchlist_hit"`
	Changed                 bool      `json:"changed"`
	RawMarketFound          bool      `json:"raw_market_found"`
	LiveOddsSaved           bool      `json:"live_odds_saved"`
	OpportunityRecalculated bool      `json:"opportunity_recalculated"`
	UnavailableReason       string    `json:"unavailable_reason,omitempty"`
	ReceivedAt              time.Time `json:"received_at"`
}

type Status struct {
	OK                  bool                            `json:"ok"`
	Addr                string                          `json:"addr"`
	DBPath              string                          `json:"db_path"`
	ExportJSONPath      string                          `json:"export_json_path"`
	AssetsLoaded        bool                            `json:"assets_loaded"`
	AssetGeneratedAt    string                          `json:"asset_generated_at"`
	AssetReadyForScan   bool                            `json:"asset_ready_for_scan"`
	RaybetWSS           string                          `json:"raybet_wss"`
	RaybetOrigin        string                          `json:"raybet_origin"`
	StakeAPI            string                          `json:"stake_api"`
	LastCollectAt       time.Time                       `json:"last_collect_at,omitempty"`
	LastRebuildAt       time.Time                       `json:"last_rebuild_at,omitempty"`
	RawMatchCount       int                             `json:"raw_match_count"`
	RawMarketCount      int                             `json:"raw_market_count"`
	LiveOddsCount       int                             `json:"live_odds_count"`
	MatchedEventCount   int                             `json:"matched_event_count"`
	WatchlistCount      int                             `json:"watchlist_count"`
	OpportunityCount    int                             `json:"opportunity_count"`
	LastRaybetMessageAt time.Time                       `json:"last_raybet_message_at,omitempty"`
	RaybetWSSStats      RaybetWSSStats                  `json:"raybet_wss_stats"`
	LastStakePollAt     time.Time                       `json:"last_stake_poll_at,omitempty"`
	LastRuntimePruneAt  time.Time                       `json:"last_runtime_prune_at,omitempty"`
	RuntimePrune        RuntimePruneStatus              `json:"runtime_prune"`
	RuntimeDiscard      RuntimeDiscardStatus            `json:"runtime_discard"`
	ScanRuntime         ScanRuntimeStatus               `json:"scan_runtime"`
	ExchangeRate        ExchangeRateStatus              `json:"exchange_rate"`
	ChromeCDP           ChromeCDPStatus                 `json:"chrome_cdp"`
	ByProvider          map[string]ProviderRuntimeStats `json:"by_provider,omitempty"`
	LastError           string                          `json:"last_error,omitempty"`
}

type ChromeCDPStatus struct {
	OK              bool      `json:"ok"`
	Status          string    `json:"status"`
	Driver          string    `json:"driver"`
	URL             string    `json:"url,omitempty"`
	Browser         string    `json:"browser,omitempty"`
	ProtocolVersion string    `json:"protocol_version,omitempty"`
	UserAgent       string    `json:"user_agent,omitempty"`
	TargetCreated   bool      `json:"target_created,omitempty"`
	WebSocketOK     bool      `json:"websocket_ok,omitempty"`
	NavigationOK    bool      `json:"navigation_ok,omitempty"`
	TestURL         string    `json:"test_url,omitempty"`
	CurrentURL      string    `json:"current_url,omitempty"`
	CheckedAt       time.Time `json:"checked_at,omitempty"`
	LastError       string    `json:"last_error,omitempty"`
}

type ChromeCDPStartResult struct {
	OK         bool      `json:"ok"`
	Status     string    `json:"status"`
	Command    []string  `json:"command,omitempty"`
	ProfileDir string    `json:"profile_dir,omitempty"`
	URL        string    `json:"url,omitempty"`
	Message    string    `json:"message,omitempty"`
	LastError  string    `json:"last_error,omitempty"`
	StartedAt  time.Time `json:"started_at,omitempty"`
}

type ExchangeRateStatus struct {
	USDTCNYRate float64   `json:"usdt_cny_rate"`
	Source      string    `json:"source,omitempty"`
	Status      string    `json:"status"`
	UpdatedAt   time.Time `json:"updated_at,omitempty"`
	LastError   string    `json:"last_error,omitempty"`
}

type ScanRuntimeStatus struct {
	Running         bool      `json:"running"`
	State           string    `json:"state"`
	IntervalSeconds int       `json:"interval_seconds"`
	WatchlistCount  int       `json:"watchlist_count"`
	RoundInFlight   bool      `json:"round_in_flight"`
	LastRoundAt     time.Time `json:"last_round_at,omitempty"`
	LastStartedAt   time.Time `json:"last_started_at,omitempty"`
	LastStoppedAt   time.Time `json:"last_stopped_at,omitempty"`
	LastError       string    `json:"last_error,omitempty"`
}

type ScanLog struct {
	ID              int64          `json:"id"`
	At              time.Time      `json:"at"`
	Level           string         `json:"level"`
	Type            string         `json:"type"`
	MatchedEventID  string         `json:"matched_event_id,omitempty"`
	Provider        string         `json:"provider,omitempty"`
	ProviderMatchID string         `json:"provider_match_id,omitempty"`
	RuntimeRef      string         `json:"runtime_ref,omitempty"`
	Message         string         `json:"message"`
	Data            map[string]any `json:"data,omitempty"`
}

type RuntimePruneStatus struct {
	RemovedMatches   int `json:"removed_matches"`
	RemovedWatchlist int `json:"removed_watchlist"`
	ActiveWatchlist  int `json:"active_watchlist"`
}

type RuntimeDiscardStatus struct {
	DiscardedWatchlist int `json:"discarded_watchlist"`
	ActiveWatchlist    int `json:"active_watchlist"`
}

type RaybetWSSStats struct {
	TotalMessages       int64                 `json:"total_messages"`
	PublishOddsMessages int64                 `json:"publish_odds_messages"`
	PublishOddsRecords  int64                 `json:"publish_odds_records"`
	WatchlistHitRecords int64                 `json:"watchlist_hit_records"`
	ChangedRecords      int64                 `json:"changed_records"`
	LastPublishOddsAt   time.Time             `json:"last_publish_odds_at,omitempty"`
	LastPublishSample   []RaybetWSSOddsSample `json:"last_publish_sample,omitempty"`
}

type RaybetWSSOddsSample struct {
	MatchID      string  `json:"match_id"`
	OddsID       string  `json:"odds_id"`
	Odds         float64 `json:"odds"`
	Status       string  `json:"status,omitempty"`
	LastUpdate   string  `json:"last_update,omitempty"`
	WatchlistHit bool    `json:"watchlist_hit"`
	Changed      bool    `json:"changed"`
}

type ProviderRuntimeStats struct {
	Matches       int `json:"matches"`
	Markets       int `json:"markets"`
	LiveOdds      int `json:"live_odds"`
	AvailableOdds int `json:"available_odds"`
	WatchItems    int `json:"watch_items"`
}

type CollectionStatus struct {
	LastCollectAt time.Time                       `json:"last_collect_at,omitempty"`
	RawMatches    int                             `json:"raw_matches"`
	RawMarkets    int                             `json:"raw_markets"`
	ByProvider    map[string]ProviderRuntimeStats `json:"by_provider"`
}

type OddsUpdateStatus struct {
	RaybetWSS     string                          `json:"raybet_wss"`
	StakeAPI      string                          `json:"stake_api"`
	Watchlist     int                             `json:"watchlist"`
	LiveOdds      int                             `json:"live_odds"`
	AvailableOdds int                             `json:"available_odds"`
	Opportunities int                             `json:"opportunities"`
	ByProvider    map[string]ProviderRuntimeStats `json:"by_provider"`
}

type RaybetBetSlipOpenRequest struct {
	ProviderMatchID string  `json:"provider_match_id"`
	RuntimeRef      string  `json:"runtime_ref"`
	Odds            float64 `json:"odds,omitempty"`
	BetAmount       float64 `json:"bet_amount,omitempty"`
}

type RaybetBetSlipOpenResult struct {
	OK              bool                `json:"ok"`
	URL             string              `json:"url"`
	ProviderMatchID string              `json:"provider_match_id"`
	RuntimeRef      string              `json:"runtime_ref"`
	Target          RaybetBetSlipTarget `json:"target"`
	Click           RaybetBetSlipClick  `json:"click"`
	Verify          RaybetBetSlipVerify `json:"verify"`
	Fill            RaybetBetSlipFill   `json:"fill"`
	FallbackOpened  bool                `json:"fallback_opened,omitempty"`
	UnsupportedOS   string              `json:"unsupported_os,omitempty"`
	Message         string              `json:"message,omitempty"`
	RawOutput       string              `json:"raw_output,omitempty"`
}

type RaybetBetSlipTarget struct {
	RuntimeRef       string   `json:"runtime_ref"`
	ScopeKey         string   `json:"scope_key"`
	ScopeLabel       string   `json:"scope_label"`
	ScopeAliases     []string `json:"scope_aliases,omitempty"`
	LineKey          string   `json:"line_key,omitempty"`
	MarketFamily     string   `json:"market_family,omitempty"`
	MarketUUID       string   `json:"market_uuid,omitempty"`
	OutcomeUUID      string   `json:"outcome_uuid,omitempty"`
	Specifiers       string   `json:"specifiers,omitempty"`
	Market           string   `json:"market"`
	MarketAliases    []string `json:"market_aliases,omitempty"`
	Selection        string   `json:"selection"`
	SelectionAliases []string `json:"selection_aliases,omitempty"`
	Odds             float64  `json:"odds"`
	BetAmount        float64  `json:"bet_amount,omitempty"`
}

type RaybetBetSlipClick struct {
	OK               bool    `json:"ok"`
	Error            string  `json:"error,omitempty"`
	ButtonText       string  `json:"button_text,omitempty"`
	ContextText      string  `json:"context_text,omitempty"`
	Candidates       int     `json:"candidates,omitempty"`
	RawCandidates    int     `json:"raw_candidates,omitempty"`
	DirectCandidates int     `json:"direct_candidates,omitempty"`
	OddsChanged      bool    `json:"odds_changed,omitempty"`
	PreviousOdds     float64 `json:"previous_odds,omitempty"`
	CurrentOdds      float64 `json:"current_odds,omitempty"`
}

type RaybetBetSlipVerify struct {
	OK            bool   `json:"ok"`
	SlipText      string `json:"slip_text,omitempty"`
	MatchedLine   string `json:"matched_line,omitempty"`
	MatchedWindow string `json:"matched_window,omitempty"`
}

type RaybetBetSlipFill struct {
	OK         bool    `json:"ok"`
	Skipped    bool    `json:"skipped,omitempty"`
	Error      string  `json:"error,omitempty"`
	Amount     float64 `json:"amount,omitempty"`
	InputValue string  `json:"input_value,omitempty"`
}

type StakeBetSlipOpenRequest struct {
	ProviderMatchID string  `json:"provider_match_id"`
	RuntimeRef      string  `json:"runtime_ref"`
	Odds            float64 `json:"odds,omitempty"`
	BetAmount       float64 `json:"bet_amount,omitempty"`
}

type StakeBetSlipOpenResult struct {
	OK              bool                 `json:"ok"`
	URL             string               `json:"url"`
	ProviderMatchID string               `json:"provider_match_id"`
	RuntimeRef      string               `json:"runtime_ref"`
	Target          StakeBetSlipTarget   `json:"target"`
	Language        StakeBetSlipLanguage `json:"language"`
	Click           StakeBetSlipClick    `json:"click"`
	Verify          StakeBetSlipVerify   `json:"verify"`
	Fill            StakeBetSlipFill     `json:"fill"`
	FallbackOpened  bool                 `json:"fallback_opened,omitempty"`
	UnsupportedOS   string               `json:"unsupported_os,omitempty"`
	Message         string               `json:"message,omitempty"`
	RawOutput       string               `json:"raw_output,omitempty"`
}

type StakeBetSlipTarget struct {
	RuntimeRef       string   `json:"runtime_ref"`
	ProviderMatchID  string   `json:"provider_match_id"`
	ProviderSlug     string   `json:"provider_slug"`
	SportSlug        string   `json:"sport_slug,omitempty"`
	GameType         string   `json:"game_type,omitempty"`
	URL              string   `json:"url"`
	FixtureProvider  string   `json:"fixture_provider,omitempty"`
	MarketUUID       string   `json:"market_uuid,omitempty"`
	OutcomeUUID      string   `json:"outcome_uuid,omitempty"`
	MarketExtID      string   `json:"market_ext_id,omitempty"`
	OutcomeExtID     string   `json:"outcome_ext_id,omitempty"`
	TemplateUUID     string   `json:"template_uuid,omitempty"`
	TemplateExtID    string   `json:"template_ext_id,omitempty"`
	Specifiers       string   `json:"specifiers,omitempty"`
	ScopeKey         string   `json:"scope_key"`
	ScopeAliases     []string `json:"scope_aliases,omitempty"`
	LineKey          string   `json:"line_key,omitempty"`
	MarketFamily     string   `json:"market_family,omitempty"`
	Market           string   `json:"market"`
	MarketAliases    []string `json:"market_aliases,omitempty"`
	Selection        string   `json:"selection"`
	SelectionAliases []string `json:"selection_aliases,omitempty"`
	Odds             float64  `json:"odds"`
	BetAmount        float64  `json:"bet_amount,omitempty"`
}

type StakeBetSlipClick struct {
	OK               bool   `json:"ok"`
	Error            string `json:"error,omitempty"`
	ButtonText       string `json:"button_text,omitempty"`
	ContextText      string `json:"context_text,omitempty"`
	Candidates       int    `json:"candidates,omitempty"`
	OddsMatched      bool   `json:"odds_matched,omitempty"`
	SelectionMatched bool   `json:"selection_matched,omitempty"`
	ClickX           int    `json:"click_x,omitempty"`
	ClickY           int    `json:"click_y,omitempty"`
}

type StakeBetSlipLanguage struct {
	OK          bool   `json:"ok"`
	Error       string `json:"error,omitempty"`
	Forced      string `json:"forced,omitempty"`
	Clicked     bool   `json:"clicked,omitempty"`
	Path        string `json:"path,omitempty"`
	ReloadedURL string `json:"reloaded_url,omitempty"`
}

type StakeBetSlipVerify struct {
	OK           bool   `json:"ok"`
	OddsMatched  bool   `json:"odds_matched,omitempty"`
	ExactStoreOK bool   `json:"exact_store_ok,omitempty"`
	SlipText     string `json:"slip_text,omitempty"`
}

type StakeBetSlipFill struct {
	OK         bool    `json:"ok"`
	Skipped    bool    `json:"skipped,omitempty"`
	Error      string  `json:"error,omitempty"`
	Amount     float64 `json:"amount,omitempty"`
	InputValue string  `json:"input_value,omitempty"`
}

type CoverageDiagnostics struct {
	GeneratedAt                time.Time                    `json:"generated_at"`
	AssetsLoaded               bool                         `json:"assets_loaded"`
	AssetGeneratedAt           string                       `json:"asset_generated_at,omitempty"`
	RawMatches                 int                          `json:"raw_matches"`
	RawMarkets                 int                          `json:"raw_markets"`
	TeamMappedMatches          int                          `json:"team_mapped_matches"`
	MatchedEvents              int                          `json:"matched_events"`
	Watchlist                  int                          `json:"watchlist"`
	ScanReadyWatchlist         int                          `json:"scan_ready_watchlist"`
	MatchedEventMarkets        int                          `json:"matched_event_markets"`
	SignatureMappedMarkets     int                          `json:"signature_mapped_markets"`
	HedgeOptionMarkets         int                          `json:"hedge_option_markets"`
	SignatureMappedNonHedge    int                          `json:"signature_mapped_non_hedge"`
	ByProvider                 map[string]CoverageProvider  `json:"by_provider"`
	ByGame                     map[string]CoverageGame      `json:"by_game"`
	HedgeGroupsByGame          map[string]int               `json:"hedge_groups_by_game"`
	UnmappedTeams              []CoverageTeamGap            `json:"unmapped_teams,omitempty"`
	UnmatchedTeamMappedMatches []CoverageMatchGap           `json:"unmatched_team_mapped_matches,omitempty"`
	UnmappedMarketSignatures   []CoverageMarketSignatureGap `json:"unmapped_market_signatures,omitempty"`
	SignatureMappedNonHedgeTop []CoverageMarketSignatureGap `json:"signature_mapped_non_hedge_top,omitempty"`
}

type CoverageProvider struct {
	RawMatches             int `json:"raw_matches"`
	RawMarkets             int `json:"raw_markets"`
	TeamMappedMatches      int `json:"team_mapped_matches"`
	MatchedEventMarkets    int `json:"matched_event_markets"`
	SignatureMappedMarkets int `json:"signature_mapped_markets"`
	HedgeOptionMarkets     int `json:"hedge_option_markets"`
	WatchItems             int `json:"watch_items"`
}

type CoverageGame struct {
	RawMatches             int `json:"raw_matches"`
	RawMarkets             int `json:"raw_markets"`
	TeamMappedMatches      int `json:"team_mapped_matches"`
	MatchedEvents          int `json:"matched_events"`
	MatchedEventMarkets    int `json:"matched_event_markets"`
	SignatureMappedMarkets int `json:"signature_mapped_markets"`
	HedgeOptionMarkets     int `json:"hedge_option_markets"`
	WatchItems             int `json:"watch_items"`
}

type CoverageTeamGap struct {
	Provider        string `json:"provider"`
	GameType        string `json:"game_type"`
	ProviderTeamKey string `json:"provider_team_key"`
	ProviderTeamID  string `json:"provider_team_id,omitempty"`
	Name            string `json:"name"`
	Matches         int    `json:"matches"`
}

type CoverageMatchGap struct {
	Provider        string  `json:"provider"`
	GameType        string  `json:"game_type"`
	ProviderMatchID string  `json:"provider_match_id"`
	MatchName       string  `json:"match_name"`
	LeagueName      string  `json:"league_name"`
	StartTime       string  `json:"start_time,omitempty"`
	StandardTeamIDs []int64 `json:"standard_team_ids"`
	Reason          string  `json:"reason"`
}

type CoverageMarketSignatureGap struct {
	Provider           string `json:"provider"`
	GameType           string `json:"game_type"`
	RawScopeSignature  string `json:"raw_scope_signature"`
	RawMarketSignature string `json:"raw_market_signature"`
	RawOptionSignature string `json:"raw_option_signature"`
	DisplayMarket      string `json:"display_market,omitempty"`
	StandardOptionID   int64  `json:"standard_market_option_id,omitempty"`
	StandardLabel      string `json:"standard_label,omitempty"`
	Count              int    `json:"count"`
}
