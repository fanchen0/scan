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
	start := time.Date(2026, 6, 11, 10, 0, 0, 0, time.UTC)
	return []RawMatch{
		{
			Provider: "raybet", ProviderMatchID: "rb1", GameType: "LOL", MatchName: "Alpha - VS - Beta", StartTime: start,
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
			Provider: "stake", ProviderMatchID: "st1", GameType: "LOL", MatchName: "Alpha - Beta", StartTime: start,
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
