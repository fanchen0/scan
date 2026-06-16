package scan

import (
	"testing"
	"time"
)

func TestParseRaybetLocalStartTime(t *testing.T) {
	loc := time.FixedZone("Asia/Shanghai", 8*60*60)
	raybet := parseAnyTimeInLocation("2026-06-12 19:30:00", loc)
	stake := parseAnyTime("2026-06-12T19:30:00+08:00")
	if !raybet.Equal(stake) {
		t.Fatalf("raybet=%s stake=%s", raybet.Format(time.RFC3339), stake.Format(time.RFC3339))
	}
	if raybet.Location().String() != "Asia/Shanghai" {
		t.Fatalf("location=%s", raybet.Location())
	}
}

func TestParseAnyTimeKeepsExplicitTimezone(t *testing.T) {
	got := parseAnyTimeInLocation("2026-06-12T19:30:00Z", time.FixedZone("Asia/Shanghai", 8*60*60))
	want := time.Date(2026, 6, 12, 19, 30, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("got=%s want=%s", got.Format(time.RFC3339), want.Format(time.RFC3339))
	}
}

func TestParseRaybetMarketBetLimits(t *testing.T) {
	collector := &HTTPCollector{}
	match := map[string]any{
		"id":              "38384455",
		"game_short_name": "LOL",
		"tournament_name": "LPL",
		"match_name":      "Alpha - VS - Beta",
		"start_time":      "2026-06-12 19:30:00",
		"status":          1,
		"team":            []any{},
		"odds": []any{
			map[string]any{
				"odds_id":          "73622919",
				"match_stage":      "final",
				"group_name":       "获胜者",
				"group_short_name": "Winner",
				"tag":              "win",
				"name":             "Alpha",
				"odds":             "1.41",
				"status":           1,
				"bet_limit":        []any{10.0, 3000.0},
			},
			map[string]any{
				"odds_id":          "73622920",
				"match_stage":      "final",
				"group_name":       "获胜者",
				"group_short_name": "Winner",
				"tag":              "win",
				"name":             "Beta",
				"odds":             "2.80",
				"status":           1,
				"bet_limit_min":    "20",
				"bet_limit_max":    "5000",
			},
		},
	}
	raw := collector.parseRaybetMatch(match, map[string]any{}, nilSafeAssets())
	if len(raw.Markets) != 2 {
		t.Fatalf("markets=%d want 2", len(raw.Markets))
	}
	if raw.Markets[0].MinStake != 10 || raw.Markets[0].MaxStake != 3000 || raw.Markets[0].LimitCurrency != "CNY" {
		t.Fatalf("array limits not parsed: %+v", raw.Markets[0])
	}
	if raw.Markets[1].MinStake != 20 || raw.Markets[1].MaxStake != 5000 || raw.Markets[1].LimitCurrency != "CNY" {
		t.Fatalf("fallback limits not parsed: %+v", raw.Markets[1])
	}
}

func TestRaybetEsportRecognizesOfficialCategories(t *testing.T) {
	tests := []map[string]any{
		{"id": 74, "name": "王者荣耀", "short_name": "KOG"},
		{"id": 1072049, "name": "彩虹六号", "short_name": "Rainbow 6"},
		{"id": 10353180, "name": "穿越火线", "short_name": "CF"},
		{"id": 153016, "name": "使命召唤", "short_name": "COD"},
		{"id": 37197927, "name": "无畏契约", "short_name": "VALORANT"},
	}
	for _, tt := range tests {
		if !isRaybetEsport(tt) {
			t.Fatalf("expected raybet esport: %+v", tt)
		}
	}
	if isRaybetEsport(map[string]any{"id": 885709, "name": "足球", "short_name": "Soccer"}) {
		t.Fatal("soccer should not be treated as raybet esport")
	}
}

func TestStakeSportCollectibleUsesEnabledEsportsWithoutDefaultWhitelist(t *testing.T) {
	if !stakeSportCollectible(map[string]any{"type": "esport", "slug": "crossfire", "enabled": true}, nil) {
		t.Fatal("enabled crossfire esport should be collectible without whitelist")
	}
	if stakeSportCollectible(map[string]any{"type": "esport", "slug": "rainbow-six-sr", "enabled": false}, nil) {
		t.Fatal("disabled esport should not be collectible")
	}
	if stakeSportCollectible(map[string]any{"type": "esport", "slug": "fifa", "enabled": true}, nil) {
		t.Fatal("ball-like esport should not be collectible")
	}
	allowed := map[string]bool{"counter-strike": true}
	if stakeSportCollectible(map[string]any{"type": "esport", "slug": "crossfire", "enabled": true}, allowed) {
		t.Fatal("whitelist should still restrict stake sports when explicitly set")
	}
}

func TestStakeFixtureWithoutMarketsStillCountsAsRawMatch(t *testing.T) {
	collector := &HTTPCollector{}
	start := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	match, ok := collector.parseStakeFixture(map[string]any{
		"fixture": map[string]any{
			"id":          "fixture-no-markets",
			"slug":        "fixture-no-markets-slug",
			"name":        "Alpha - Beta",
			"status":      "active",
			"startTime":   start,
			"competitors": []any{"Alpha", "Beta"},
		},
		"sport":      map[string]any{"name": "Crossfire", "slug": "crossfire"},
		"category":   map[string]any{"slug": "international"},
		"tournament": map[string]any{"id": "tournament", "name": "League", "slug": "league"},
	}, nilSafeAssets())
	if !ok {
		t.Fatal("expected fixture without markets to parse")
	}
	if match.ProviderMatchID != "fixture-no-markets" || match.GameType != "CF" || len(match.Markets) != 0 {
		t.Fatalf("bad raw match: %+v", match)
	}
}

func TestStakeGraphQLEnrichesExactMarketOutcomeIDs(t *testing.T) {
	collector := &HTTPCollector{}
	payload := map[string]any{
		"fixture": map[string]any{
			"id":          "fixture-uuid",
			"slug":        "699321-solary-galions",
			"name":        "Solary - Galions",
			"status":      "active",
			"competitors": []any{"Solary", "Galions"},
		},
		"sport":      map[string]any{"name": "League of Legends", "slug": "league-of-legends"},
		"category":   map[string]any{"name": "International", "slug": "international-3"},
		"tournament": map[string]any{"id": "tournament-uuid", "name": "EM 2026 Spring Main Event", "slug": "em-2026-spring-main-event-t6"},
		"groups": []any{
			map[string]any{
				"name": "Map Handicap",
				"markets": []any{
					map[string]any{
						"name":       "Map Handicap",
						"status":     "active",
						"specifiers": "variant=way:two|handicap=1.5",
						"outcomes": []any{
							map[string]any{"name": "Galions", "odds": "1.95", "active": true},
							map[string]any{"name": "Solary", "odds": "1.90", "active": true},
						},
					},
				},
			},
		},
	}
	graphPayload := map[string]any{
		"data": map[string]any{
			"slugFixture": map[string]any{
				"id":       "fixture-uuid",
				"provider": "oddin",
				"slug":     "699321-solary-galions",
				"groups": []any{
					map[string]any{
						"id":   "group-handicap",
						"name": "Main",
						"templates": []any{
							map[string]any{
								"id":    "template-handicap",
								"name":  "Map Handicap",
								"extId": "template-ext",
								"markets": []any{
									map[string]any{
										"id":            "market-uuid",
										"extId":         "market-ext",
										"templateExtId": "market-template-ext",
										"name":          "Map Handicap",
										"specifiers":    "handicap=1.5|variant=way:two",
										"outcomes": []any{
											map[string]any{"id": "outcome-galions", "extId": "outcome-galions-ext", "name": "Galions (1.5)", "odds": "1.95", "active": true},
											map[string]any{"id": "outcome-solary", "extId": "outcome-solary-ext", "name": "Solary (-1.5)", "odds": "1.90", "active": true},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
	if !enrichStakePayloadWithGraphQL(payload, graphPayload) {
		t.Fatal("expected graphql enrichment")
	}
	match, ok := collector.parseStakeFixture(payload, nilSafeAssets())
	if !ok {
		t.Fatal("expected parsed stake fixture")
	}
	if match.StakeProvider != "oddin" {
		t.Fatalf("stake provider=%q want oddin", match.StakeProvider)
	}
	var galions RawMarket
	for _, market := range match.Markets {
		if market.OptionProviderTeamName == "Galions" {
			galions = market
			break
		}
	}
	if galions.MarketUUID != "market-uuid" || galions.OutcomeUUID != "outcome-galions" {
		t.Fatalf("ids not enriched: %+v", galions)
	}
	if galions.MarketExtID != "market-ext" || galions.OutcomeExtID != "outcome-galions-ext" || galions.TemplateUUID != "template-handicap" || galions.TemplateExtID != "market-template-ext" {
		t.Fatalf("extended ids not enriched: %+v", galions)
	}
	if galions.RuntimeRef != "market-uuid::outcome-galions::variant=way:two|handicap=1.5" {
		t.Fatalf("runtime_ref=%q", galions.RuntimeRef)
	}
}
