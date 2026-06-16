package scan

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadAssetsAndBuildScan(t *testing.T) {
	dir := t.TempDir()
	exportPath := filepath.Join(dir, "export.json")
	body, _ := json.Marshal(testSnapshot())
	if err := os.WriteFile(exportPath, body, 0o644); err != nil {
		t.Fatal(err)
	}
	assets, err := LoadAssets(exportPath)
	if err != nil {
		t.Fatalf("LoadAssets: %v", err)
	}
	matches := testRawMatches()
	events, watch, opportunities := BuildScan(assets, matches, 1000, 0, 24*60)
	if len(events) != 1 {
		t.Fatalf("events=%d want 1", len(events))
	}
	if events[0].OrderRelation != "same_order" {
		t.Fatalf("order=%s", events[0].OrderRelation)
	}
	if len(watch) != 2 {
		t.Fatalf("watch=%d want 2", len(watch))
	}
	if len(opportunities) != 1 {
		t.Fatalf("opportunities=%d want 1", len(opportunities))
	}
	opp := opportunities[0]
	if !opp.IsOpportunity || opp.EdgePct <= 0 {
		t.Fatalf("bad opportunity: %+v", opp)
	}
	if opp.RaybetStake <= 0 || opp.StakeStake <= 0 || opp.ExpectedProfit <= 0 {
		t.Fatalf("bad stake split: %+v", opp)
	}
}

func TestSplitStakeBalancesReturn(t *testing.T) {
	rb, st, ret, profit := SplitStake(1000, 2.2, 2.2)
	if math.Abs(rb-500) > 0.0001 || math.Abs(st-500) > 0.0001 {
		t.Fatalf("stakes=%v/%v", rb, st)
	}
	if math.Abs(ret-1100) > 0.0001 || math.Abs(profit-100) > 0.0001 {
		t.Fatalf("return=%v profit=%v", ret, profit)
	}
}

func TestStakeSizingFixedRaybet(t *testing.T) {
	rb, st, total, ret, profit := CalculateStakeSizing(StakeSizing{Mode: StakeSizingFixedRaybet, Amount: 500}, 2, 4)
	if math.Abs(rb-500) > 0.0001 || math.Abs(st-250) > 0.0001 {
		t.Fatalf("stakes=%v/%v", rb, st)
	}
	if math.Abs(total-750) > 0.0001 || math.Abs(ret-1000) > 0.0001 || math.Abs(profit-250) > 0.0001 {
		t.Fatalf("total=%v return=%v profit=%v", total, ret, profit)
	}
}

func TestStakeSizingFixedStake(t *testing.T) {
	rb, st, total, ret, profit := CalculateStakeSizing(StakeSizing{Mode: StakeSizingFixedStake, Amount: 300}, 3, 1.5)
	if math.Abs(rb-150) > 0.0001 || math.Abs(st-300) > 0.0001 {
		t.Fatalf("stakes=%v/%v", rb, st)
	}
	if math.Abs(total-450) > 0.0001 || math.Abs(ret-450) > 0.0001 || math.Abs(profit) > 0.0001 {
		t.Fatalf("total=%v return=%v profit=%v", total, ret, profit)
	}
}

func TestOpportunitySizingCapsRaybetAtMaxStake(t *testing.T) {
	watch := []WatchItem{{
		ID:             "cap",
		MatchedEventID: "event",
		GameType:       "LOL",
		Raybet:         &RawMarket{Provider: "raybet", Odds: 1.9, Available: true, MaxStake: 500, LimitCurrency: "CNY"},
		Stake:          &RawMarket{Provider: "stake", Odds: 1.95, Available: true},
	}}
	candidates := CalculateOpportunityCandidatesWithSizing(watch, StakeSizing{Mode: StakeSizingFixedRaybet, Amount: 1000}, -10)
	if len(candidates) != 1 {
		t.Fatalf("candidates=%d want 1", len(candidates))
	}
	item := candidates[0]
	wantStake := 500 * 1.9 / 1.95
	wantTotal := 500 + wantStake
	wantReturn := math.Min(500*1.9, wantStake*1.95)
	if math.Abs(item.RaybetStake-500) > 0.0001 {
		t.Fatalf("raybet stake=%v want capped 500", item.RaybetStake)
	}
	if math.Abs(item.StakeStake-wantStake) > 0.0001 {
		t.Fatalf("stake stake=%v want %v", item.StakeStake, wantStake)
	}
	if math.Abs(item.TotalStake-wantTotal) > 0.0001 || math.Abs(item.ExpectedReturn-wantReturn) > 0.0001 {
		t.Fatalf("total/return=%v/%v want %v/%v", item.TotalStake, item.ExpectedReturn, wantTotal, wantReturn)
	}
}

func TestOpportunityCandidatesAllowNegativeEdgeFilter(t *testing.T) {
	assets := mustTestAssets(t)
	matches := testRawMatches()
	events, watch, opportunities := BuildScan(assets, matches, 1000, 0, 24*60)
	if len(events) != 1 || len(watch) != 2 || len(opportunities) != 1 {
		t.Fatalf("setup events/watch/opportunities=%d/%d/%d", len(events), len(watch), len(opportunities))
	}
	candidates := CalculateOpportunityCandidatesWithSizing(watch, StakeSizing{Mode: StakeSizingFixedRaybet, Amount: 500}, -20)
	if len(candidates) != 2 {
		t.Fatalf("candidates=%d want 2", len(candidates))
	}
	var hasNegative bool
	for _, item := range candidates {
		if item.SizingMode != StakeSizingFixedRaybet || item.SizingAmount != 500 || item.RaybetStake != 500 {
			t.Fatalf("candidate did not use custom sizing: %+v", item)
		}
		if item.EdgePct < 0 {
			hasNegative = true
			if item.IsOpportunity {
				t.Fatalf("negative candidate should not be marked opportunity: %+v", item)
			}
			if item.ExpectedProfit >= 0 {
				t.Fatalf("negative candidate should keep negative expected profit: %+v", item)
			}
		}
	}
	if !hasNegative {
		t.Fatalf("expected at least one negative edge candidate: %+v", candidates)
	}
}

func TestMatchEventsUsesStandardTeamSetSameOrder(t *testing.T) {
	events := MatchEvents(testRawMatches(), 24*60)
	if len(events) != 1 {
		t.Fatalf("events=%d want 1", len(events))
	}
	if events[0].GameType != "LOL" {
		t.Fatalf("game_type=%s", events[0].GameType)
	}
	if events[0].OrderRelation != "same_order" {
		t.Fatalf("order=%s want same_order", events[0].OrderRelation)
	}
	if !sameIDSet(events[0].StandardTeamIDs, []int64{1, 2}) {
		t.Fatalf("team ids=%v want [1 2]", events[0].StandardTeamIDs)
	}
}

func TestMatchEventsUsesStandardTeamSetReverseOrder(t *testing.T) {
	matches := testRawMatches()
	matches[1].Teams[0], matches[1].Teams[1] = matches[1].Teams[1], matches[1].Teams[0]
	events := MatchEvents(matches, 24*60)
	if len(events) != 1 {
		t.Fatalf("events=%d want 1", len(events))
	}
	if events[0].OrderRelation != "reverse_order" {
		t.Fatalf("order=%s want reverse_order", events[0].OrderRelation)
	}
}

func TestMatchEventsRequiresSameGameType(t *testing.T) {
	matches := testRawMatches()
	matches[1].GameType = "CS2"
	for i := range matches[1].Teams {
		matches[1].Teams[i].GameType = "CS2"
	}
	events := MatchEvents(matches, 24*60)
	if len(events) != 0 {
		t.Fatalf("events=%d want 0 for different game_type", len(events))
	}
}

func TestMatchEventsRequiresBothTeamsMapped(t *testing.T) {
	matches := testRawMatches()
	matches[1].Teams[1].StandardTeamID = 0
	events := MatchEvents(matches, 24*60)
	if len(events) != 0 {
		t.Fatalf("events=%d want 0 for missing standard team", len(events))
	}
}

func TestMatchEventsRejectsTimeDiffOver24Hours(t *testing.T) {
	matches := testRawMatches()
	matches[1].StartTime = matches[0].StartTime.Add(25 * time.Hour)
	events := MatchEvents(matches, 24*60)
	if len(events) != 0 {
		t.Fatalf("events=%d want 0 for over 24h diff", len(events))
	}
}

func TestMatchEventsKeepsDuplicateTeamSetWithin24Hours(t *testing.T) {
	matches := testRawMatches()
	rb2 := matches[0]
	rb2.ProviderMatchID = "rb2"
	rb2.StartTime = rb2.StartTime.Add(3 * time.Hour)
	st2 := matches[1]
	st2.ProviderMatchID = "st2"
	st2.StartTime = st2.StartTime.Add(3 * time.Hour)
	matches = append(matches, rb2, st2)

	events := MatchEvents(matches, 24*60)
	if len(events) != 4 {
		t.Fatalf("events=%d want 4 duplicate candidates", len(events))
	}
	for _, event := range events {
		if event.Risk != duplicateTeamSetRisk {
			t.Fatalf("event %s risk=%s want %s", event.ID, event.Risk, duplicateTeamSetRisk)
		}
	}
	watch := BuildWatchlistAt(mustTestAssets(t), events, matches, time.Now(), time.Minute)
	if len(watch) != 0 {
		t.Fatalf("duplicate team-set events should not enter watchlist, got %d", len(watch))
	}
}

func TestApplyLiveMarketsUpdatesWatchOdds(t *testing.T) {
	watch := []WatchItem{{
		Raybet: &RawMarket{Provider: "raybet", ProviderMatchID: "rb1", RuntimeRef: "rba", DisplayMarket: "mapped", LineKey: "+1.5", Odds: 1.8, Available: true, MinStake: 10, MaxStake: 3000, LimitCurrency: "CNY"},
		Stake:  &RawMarket{Provider: "stake", ProviderMatchID: "st1", RuntimeRef: "sta", Odds: 2.1, Available: true},
	}}
	live := map[string]RawMarket{
		liveMarketKey("raybet", "rb1", "rba"): {Provider: "raybet", ProviderMatchID: "rb1", RuntimeRef: "rba", DisplayMarket: "raw", Odds: 2.4, Available: true, Status: "1"},
	}
	updated := ApplyLiveMarkets(watch, live)
	if updated[0].Raybet.Odds != 2.4 || updated[0].Stake.Odds != 2.1 {
		t.Fatalf("unexpected odds after live apply: %+v", updated[0])
	}
	if updated[0].Raybet.LineKey != "+1.5" || updated[0].Raybet.DisplayMarket != "mapped" {
		t.Fatalf("live apply should preserve mapped fields: %+v", updated[0].Raybet)
	}
	if updated[0].Raybet.MinStake != 10 || updated[0].Raybet.MaxStake != 3000 || updated[0].Raybet.LimitCurrency != "CNY" {
		t.Fatalf("live apply should preserve limits: %+v", updated[0].Raybet)
	}
}

func TestWatchlistSkipsAlreadyStartedMatchedEvent(t *testing.T) {
	assets := mustTestAssets(t)
	matches := testRawMatches()
	started := time.Now().Add(-5 * time.Minute).UTC().Truncate(time.Second)
	for i := range matches {
		matches[i].StartTime = started
	}
	events := MatchEvents(matches, 24*60)
	if len(events) != 1 {
		t.Fatalf("events=%d want 1", len(events))
	}
	watch := BuildWatchlistAt(assets, events, matches, time.Now(), time.Minute)
	if len(watch) != 0 {
		t.Fatalf("watch=%d want 0 for already-started match", len(watch))
	}
}

func TestWatchlistSkipsFinishedMatchedEvent(t *testing.T) {
	assets := mustTestAssets(t)
	matches := testRawMatches()
	matches[1].RawStatus = "finished"
	events := MatchEvents(matches, 24*60)
	if len(events) != 1 {
		t.Fatalf("events=%d want 1", len(events))
	}
	watch := BuildWatchlistAt(assets, events, matches, time.Now(), time.Minute)
	if len(watch) != 0 {
		t.Fatalf("watch=%d want 0 for finished match", len(watch))
	}
}

func TestWatchlistSkipsUnavailableInitialMarkets(t *testing.T) {
	assets := mustTestAssets(t)
	matches := testRawMatches()
	for i := range matches[0].Markets {
		matches[0].Markets[i].Available = false
		matches[0].Markets[i].Status = "4"
	}
	events := MatchEvents(matches, 24*60)
	if len(events) != 1 {
		t.Fatalf("events=%d want 1", len(events))
	}
	watch := BuildWatchlistAt(assets, events, matches, time.Now(), time.Minute)
	if len(watch) != 0 {
		t.Fatalf("watch=%d want 0 for unavailable initial markets", len(watch))
	}
}

func TestCoverageDiagnosticsUsesScanRules(t *testing.T) {
	assets := mustTestAssets(t)
	diag := BuildCoverageDiagnostics(assets, testRawMatches(), 24*60)
	if !diag.AssetsLoaded {
		t.Fatal("expected assets loaded")
	}
	if diag.RawMatches != 2 || diag.RawMarkets != 4 || diag.TeamMappedMatches != 2 {
		t.Fatalf("bad raw/team counts: %+v", diag)
	}
	if diag.MatchedEvents != 1 || diag.Watchlist != 2 || diag.ScanReadyWatchlist != 2 {
		t.Fatalf("bad scan counts: %+v", diag)
	}
	if diag.MatchedEventMarkets != 4 || diag.SignatureMappedMarkets != 4 || diag.HedgeOptionMarkets != 4 {
		t.Fatalf("bad market counts: %+v", diag)
	}
	if len(diag.UnmappedTeams) != 0 || len(diag.UnmappedMarketSignatures) != 0 {
		t.Fatalf("unexpected gaps: %+v", diag)
	}
	if diag.ByProvider["raybet"].WatchItems != 2 || diag.ByProvider["stake"].WatchItems != 2 {
		t.Fatalf("bad provider watch counts: %+v", diag.ByProvider)
	}
}

func TestWatchlistRejectsSameSignedHandicapDifferentTeams(t *testing.T) {
	assets := mustTestAssetsFromSnapshot(t, testHandicapSnapshot())
	matches := testHandicapMatches("-1.5", "-1.5")
	events := MatchEvents(matches, 24*60)
	if len(events) != 1 {
		t.Fatalf("events=%d want 1", len(events))
	}
	watch := BuildWatchlistAt(assets, events, matches, time.Now(), time.Minute)
	if len(watch) != 0 {
		t.Fatalf("watch=%d want 0 for same-signed handicap pair: %+v", len(watch), watch[0])
	}
}

func TestWatchlistKeepsOppositeSignedHandicapDifferentTeams(t *testing.T) {
	assets := mustTestAssetsFromSnapshot(t, testHandicapSnapshot())
	matches := testHandicapMatches("-1.5", "+1.5")
	events := MatchEvents(matches, 24*60)
	if len(events) != 1 {
		t.Fatalf("events=%d want 1", len(events))
	}
	watch := BuildWatchlistAt(assets, events, matches, time.Now(), time.Minute)
	if len(watch) != 1 {
		t.Fatalf("watch=%d want 1 for opposite-signed handicap pair", len(watch))
	}
	if watch[0].LineKey != "-1.5 / +1.5" {
		t.Fatalf("line_key=%q want -1.5 / +1.5", watch[0].LineKey)
	}
}

func TestExtractHandicapLineKeyPrefersOutcomeDisplayLine(t *testing.T) {
	raw := RawMarket{
		DisplayMarket: "Map 1 Handicap / Alpha (+1.5)",
		Specifiers:    "handicap=-1.5",
	}
	if got := ExtractHandicapLineKey("threshold", raw); got != "+1.5" {
		t.Fatalf("line=%q want +1.5", got)
	}
}

func TestTemplateMatchesMapN(t *testing.T) {
	template := ProviderSignatureMapping{
		Provider:           "raybet",
		GameType:           "CS2",
		RawScopeSignature:  "map1",
		RawMarketSignature: "CS2|map1|total|rounds",
		RawOptionSignature: "over_under|over",
		Market:             &StandardMarket{ScopePattern: "map_n"},
	}
	raw := RawMarket{
		Provider:           "raybet",
		GameType:           "CS2",
		RawScopeSignature:  "map2",
		RawMarketSignature: "cs2|map2|total|rounds",
		RawOptionSignature: "over_under|over",
	}
	if !TemplateMatchesRaw(template, raw) {
		t.Fatal("map_n template should match another map instance")
	}
}

func mustTestAssets(t *testing.T) *AssetIndex {
	return mustTestAssetsFromSnapshot(t, testSnapshot())
}

func mustTestAssetsFromSnapshot(t *testing.T, snapshot ExportSnapshot) *AssetIndex {
	t.Helper()
	dir := t.TempDir()
	exportPath := filepath.Join(dir, "export.json")
	body, _ := json.Marshal(snapshot)
	if err := os.WriteFile(exportPath, body, 0o644); err != nil {
		t.Fatal(err)
	}
	assets, err := LoadAssets(exportPath)
	if err != nil {
		t.Fatalf("LoadAssets: %v", err)
	}
	return assets
}

func testHandicapSnapshot() ExportSnapshot {
	snapshot := testSnapshot()
	snapshot.Tables.StandardMarkets = []StandardMarket{
		{ID: 11, GameType: "LOL", ScopePattern: "series", MarketKey: "map_handicap", DisplayName: "地图让分", BetType: "handicap", SubjectType: "team", LinePolicy: "threshold"},
	}
	snapshot.Tables.StandardMarketOptions = []StandardMarketOption{
		{ID: 21, StandardMarketID: 11, OptionKind: "team", OptionValue: "standard_team", DisplayName: "不同标准队伍"},
	}
	snapshot.Tables.ProviderSignatureMappings = []ProviderSignatureMapping{
		{ID: 110, Provider: "raybet", GameType: "LOL", RawScopeSignature: "series", RawMarketSignature: "LOL|series|handicap|map", RawOptionSignature: "team|*", StandardMarketID: 11, StandardMarketOptionID: 21, Status: "active"},
		{ID: 111, Provider: "stake", GameType: "LOL", RawScopeSignature: "series", RawMarketSignature: "LOL|Map Handicap|map", RawOptionSignature: "team|*", StandardMarketID: 11, StandardMarketOptionID: 21, Status: "active"},
	}
	snapshot.Tables.StandardHedgeGroups = []StandardHedgeGroup{
		{ID: 31, GameType: "LOL", Name: "series 地图让分 不同队伍对冲", OptionAID: 21, OptionBID: 21, HedgePolicy: "different_selection_two_way", Status: "active"},
	}
	return snapshot
}

func testHandicapMatches(raybetLine, stakeLine string) []RawMatch {
	start := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	return []RawMatch{
		{
			Provider: "raybet", ProviderMatchID: "rb1", GameType: "LOL", MatchName: "Alpha - VS - Beta", StartTime: start, Status: "prematch", RawStatus: "1",
			Teams: []RawTeam{
				{Provider: "raybet", GameType: "LOL", ProviderTeamKey: "101", Name: "Alpha", Position: 1, StandardTeamID: 1, StandardName: "Alpha"},
				{Provider: "raybet", GameType: "LOL", ProviderTeamKey: "102", Name: "Beta", Position: 2, StandardTeamID: 2, StandardName: "Beta"},
			},
			Markets: []RawMarket{
				{Provider: "raybet", ProviderMatchID: "rb1", RuntimeRef: "rb-handicap", GameType: "LOL", DisplayMarket: "final / 地图让分 / Beta让分" + raybetLine, RawScopeSignature: "series", RawMarketSignature: "LOL|series|handicap|map", RawOptionSignature: "team|team_b", Odds: 2.2, Available: true, OptionStandardTeamID: 2, OptionStandardTeamName: "Beta"},
			},
		},
		{
			Provider: "stake", ProviderMatchID: "st1", GameType: "LOL", MatchName: "Alpha - Beta", StartTime: start, Status: "prematch", RawStatus: "active",
			Teams: []RawTeam{
				{Provider: "stake", GameType: "LOL", ProviderTeamKey: "alpha", Name: "Alpha", Position: 1, StandardTeamID: 1, StandardName: "Alpha"},
				{Provider: "stake", GameType: "LOL", ProviderTeamKey: "beta", Name: "Beta", Position: 2, StandardTeamID: 2, StandardName: "Beta"},
			},
			Markets: []RawMarket{
				{Provider: "stake", ProviderMatchID: "st1", RuntimeRef: "st-handicap", GameType: "LOL", DisplayMarket: "Map Handicap / Alpha (" + stakeLine + ")", RawScopeSignature: "series", RawMarketSignature: "LOL|Map Handicap|map", RawOptionSignature: "team|team_a", Odds: 2.1, Available: true, Specifiers: "handicap=-1.5", OptionStandardTeamID: 1, OptionStandardTeamName: "Alpha"},
			},
		},
	}
}

func testSnapshot() ExportSnapshot {
	return ExportSnapshot{
		SchemaVersion:       "bzh.standardization.v2",
		ExportMode:          "production",
		GeneratedAt:         "2026-06-11T00:00:00Z",
		ReadyForScan:        true,
		CompleteOptionCount: 1,
		HedgeGroupCount:     1,
		Tables: ExportTables{
			StandardTeams: []StandardTeam{
				{ID: 1, GameType: "LOL", DisplayName: "Alpha"},
				{ID: 2, GameType: "LOL", DisplayName: "Beta"},
			},
			ProviderTeamMappings: []ProviderTeamMapping{
				{Provider: "raybet", GameType: "LOL", ProviderTeamKey: "101", StandardTeamID: 1, Status: "active"},
				{Provider: "raybet", GameType: "LOL", ProviderTeamKey: "102", StandardTeamID: 2, Status: "active"},
				{Provider: "stake", GameType: "LOL", ProviderTeamKey: "alpha", StandardTeamID: 1, Status: "active"},
				{Provider: "stake", GameType: "LOL", ProviderTeamKey: "beta", StandardTeamID: 2, Status: "active"},
			},
			StandardMarkets: []StandardMarket{
				{ID: 10, GameType: "LOL", ScopePattern: "series", MarketKey: "match_winner", DisplayName: "全场胜负", BetType: "winner", SubjectType: "match", LinePolicy: "none"},
			},
			StandardMarketOptions: []StandardMarketOption{
				{ID: 20, StandardMarketID: 10, OptionKind: "team", OptionValue: "standard_team", DisplayName: "队伍"},
			},
			ProviderSignatureMappings: []ProviderSignatureMapping{
				{ID: 100, Provider: "raybet", GameType: "LOL", RawScopeSignature: "series", RawMarketSignature: "LOL|series|win|winner", RawOptionSignature: "team|*", StandardMarketID: 10, StandardMarketOptionID: 20, Status: "active"},
				{ID: 101, Provider: "stake", GameType: "LOL", RawScopeSignature: "series", RawMarketSignature: "LOL|Match Winner - Twoway|way", RawOptionSignature: "team|*", StandardMarketID: 10, StandardMarketOptionID: 20, Status: "active"},
			},
			StandardHedgeGroups: []StandardHedgeGroup{
				{ID: 30, GameType: "LOL", Name: "全场胜负不同队伍对冲", OptionAID: 20, OptionBID: 20, HedgePolicy: "different_selection_two_way", Status: "active"},
			},
		},
	}
}

func testRawMatches() []RawMatch {
	start := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	return []RawMatch{
		{
			Provider: "raybet", ProviderMatchID: "rb1", GameType: "LOL", MatchName: "Alpha - VS - Beta", StartTime: start, Status: "prematch", RawStatus: "1",
			Teams: []RawTeam{
				{Provider: "raybet", GameType: "LOL", ProviderTeamKey: "101", Name: "Alpha", Position: 1, StandardTeamID: 1, StandardName: "Alpha"},
				{Provider: "raybet", GameType: "LOL", ProviderTeamKey: "102", Name: "Beta", Position: 2, StandardTeamID: 2, StandardName: "Beta"},
			},
			Markets: []RawMarket{
				{Provider: "raybet", ProviderMatchID: "rb1", RuntimeRef: "rba", GameType: "LOL", RawScopeSignature: "series", RawMarketSignature: "LOL|series|win|winner", RawOptionSignature: "team|team_a", Odds: 2.2, Available: true, SelectionKey: "standard_team:1", OptionStandardTeamID: 1},
				{Provider: "raybet", ProviderMatchID: "rb1", RuntimeRef: "rbb", GameType: "LOL", RawScopeSignature: "series", RawMarketSignature: "LOL|series|win|winner", RawOptionSignature: "team|team_b", Odds: 1.7, Available: true, SelectionKey: "standard_team:2", OptionStandardTeamID: 2},
			},
		},
		{
			Provider: "stake", ProviderMatchID: "st1", GameType: "LOL", MatchName: "Alpha - Beta", StartTime: start, Status: "prematch", RawStatus: "active",
			Teams: []RawTeam{
				{Provider: "stake", GameType: "LOL", ProviderTeamKey: "alpha", Name: "Alpha", Position: 1, StandardTeamID: 1, StandardName: "Alpha"},
				{Provider: "stake", GameType: "LOL", ProviderTeamKey: "beta", Name: "Beta", Position: 2, StandardTeamID: 2, StandardName: "Beta"},
			},
			Markets: []RawMarket{
				{Provider: "stake", ProviderMatchID: "st1", RuntimeRef: "sta", GameType: "LOL", RawScopeSignature: "series", RawMarketSignature: "LOL|Match Winner - Twoway|way", RawOptionSignature: "team|team_a", Odds: 1.7, Available: true, SelectionKey: "standard_team:1", OptionStandardTeamID: 1},
				{Provider: "stake", ProviderMatchID: "st1", RuntimeRef: "stb", GameType: "LOL", RawScopeSignature: "series", RawMarketSignature: "LOL|Match Winner - Twoway|way", RawOptionSignature: "team|team_b", Odds: 2.2, Available: true, SelectionKey: "standard_team:2", OptionStandardTeamID: 2},
			},
		},
	}
}
