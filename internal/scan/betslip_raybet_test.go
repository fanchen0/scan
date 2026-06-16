package scan

import (
	"strings"
	"testing"
)

func TestRaybetBetSlipTargetFromMarket(t *testing.T) {
	market := RawMarket{
		Provider:               "raybet",
		ProviderMatchID:        "38398292",
		RuntimeRef:             "74204869",
		DisplayMarket:          "map1 / 第一手枪局获胜者 / G2 Esports",
		ScopeInstanceKey:       "map1",
		RawMarketSignature:     "CS2|map1|winner|1st Pistol Round - Winner",
		Odds:                   1.88,
		OptionProviderTeamName: "G2 Esports",
	}
	target := raybetBetSlipTargetFromMarket(market)
	if target.ScopeLabel != "地图1" {
		t.Fatalf("scope label=%q want 地图1", target.ScopeLabel)
	}
	if target.Market != "第一手枪局获胜者" {
		t.Fatalf("market=%q", target.Market)
	}
	if target.Selection != "G2 Esports" {
		t.Fatalf("selection=%q", target.Selection)
	}
	if target.Odds != 1.88 {
		t.Fatalf("odds=%v", target.Odds)
	}
	if !containsString(target.ScopeAliases, "Map 1") {
		t.Fatalf("scope aliases=%v want Map 1", target.ScopeAliases)
	}
	if !containsString(target.MarketAliases, "1st Pistol Round - Winner") {
		t.Fatalf("market aliases=%v want english pistol alias", target.MarketAliases)
	}
	if target.MarketFamily != betSlipFamilyPistolWinner {
		t.Fatalf("market_family=%q want %q", target.MarketFamily, betSlipFamilyPistolWinner)
	}
}

func TestRaybetBetSlipTargetKeepsHandicapSelection(t *testing.T) {
	market := RawMarket{
		DisplayMarket:          "final / 地图让分 / Team Falcons让分+1.5",
		ScopeInstanceKey:       "series",
		Odds:                   1.42,
		OptionProviderTeamName: "Team Falcons",
		OptionStandardTeamName: "Team Falcons",
	}
	target := raybetBetSlipTargetFromMarket(market)
	if target.ScopeLabel != "全场" {
		t.Fatalf("scope label=%q want 全场", target.ScopeLabel)
	}
	if target.Selection != "Team Falcons让分+1.5" {
		t.Fatalf("selection=%q", target.Selection)
	}
	if target.LineKey != "+1.5" {
		t.Fatalf("line_key=%q want +1.5", target.LineKey)
	}
	if !containsString(target.SelectionAliases, "Team Falcons +1.5") {
		t.Fatalf("selection aliases=%v want handicap alias", target.SelectionAliases)
	}
	if target.MarketFamily != betSlipFamilyMapHandicap {
		t.Fatalf("market_family=%q want %q", target.MarketFamily, betSlipFamilyMapHandicap)
	}
}

func TestRaybetBetSlipTargetAddsOddEvenAliases(t *testing.T) {
	market := RawMarket{
		Provider:           "raybet",
		ProviderMatchID:    "38398560",
		RuntimeRef:         "74231049",
		DisplayMarket:      "r1 / 杀敌总数单双 / 比分为单",
		ScopeInstanceKey:   "map1",
		RawMarketSignature: "LOL|r1|oe|Total Kills Odd/Even",
		RawOptionSignature: "enum_value|odd",
		Odds:               1.90,
	}
	target := raybetBetSlipTargetFromMarket(market)
	if target.MarketFamily != betSlipFamilyOddEvenKills {
		t.Fatalf("market_family=%q want %q", target.MarketFamily, betSlipFamilyOddEvenKills)
	}
	if !containsString(target.MarketAliases, "Total Kills Odd/Even") {
		t.Fatalf("market aliases=%v want Total Kills Odd/Even", target.MarketAliases)
	}
	if !containsString(target.SelectionAliases, "odd") {
		t.Fatalf("selection aliases=%v want odd", target.SelectionAliases)
	}
}

func TestRaybetBetSlipTargetAddsRoundOddEvenAliases(t *testing.T) {
	market := RawMarket{
		Provider:           "raybet",
		ProviderMatchID:    "38398301",
		RuntimeRef:         "74208550",
		DisplayMarket:      "map1 / 回合总数单双 / 比分为双",
		ScopeInstanceKey:   "map1",
		RawMarketSignature: "CS2|map1|oe|Total Rounds Odd/Even",
		RawOptionSignature: "enum_value|even",
		Odds:               1.75,
	}
	target := raybetBetSlipTargetFromMarket(market)
	if target.MarketFamily != betSlipFamilyOddEvenKills {
		t.Fatalf("market_family=%q want %q", target.MarketFamily, betSlipFamilyOddEvenKills)
	}
	if !containsString(target.MarketAliases, "Total Rounds Odd/Even") {
		t.Fatalf("market aliases=%v want Total Rounds Odd/Even", target.MarketAliases)
	}
	if !containsString(target.SelectionAliases, "even") {
		t.Fatalf("selection aliases=%v want even", target.SelectionAliases)
	}
}

func TestRaybetBetSlipTargetAddsObjectiveAliases(t *testing.T) {
	tests := []struct {
		name       string
		market     RawMarket
		family     string
		wantMarket string
	}{
		{
			name: "first blood",
			market: RawMarket{
				DisplayMarket:      "r1 / 获得一血 / Galions",
				ScopeInstanceKey:   "map1",
				RawMarketSignature: "LOL|r1|win|Draw First Blood",
				Odds:               1.97,
			},
			family:     betSlipFamilyFirstBlood,
			wantMarket: "First Blood",
		},
		{
			name: "first baron",
			market: RawMarket{
				DisplayMarket:      "r1 / 击杀第一条大龙 / SLY",
				ScopeInstanceKey:   "map1",
				RawMarketSignature: "LOL|r1|win|Slain the First Baron",
				Odds:               1.60,
			},
			family:     betSlipFamilyFirstBaron,
			wantMarket: "First Baron",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			target := raybetBetSlipTargetFromMarket(tc.market)
			if target.MarketFamily != tc.family {
				t.Fatalf("market_family=%q want %q", target.MarketFamily, tc.family)
			}
			if !containsString(target.MarketAliases, tc.wantMarket) {
				t.Fatalf("market aliases=%v want %s", target.MarketAliases, tc.wantMarket)
			}
		})
	}
}

func TestRaybetBetSlipTargetAddsStandardTeamAlias(t *testing.T) {
	market := RawMarket{
		DisplayMarket:          "map2 / 获胜者 / Na`Vi",
		ScopeInstanceKey:       "map2",
		Odds:                   1.65,
		OptionProviderTeamName: "Na`Vi",
		OptionStandardTeamName: "Natus Vincere",
		RawMarketSignature:     "CS2|map2|winner|Map 2 Winner",
		StandardMarketOptionID: 1,
		OptionStandardTeamID:   38,
		StandardMarketID:       1,
		StandardBetType:        "winner",
		StandardLabel:          "地图获胜者 / 不同标准队伍",
	}
	target := raybetBetSlipTargetFromMarket(market)
	if target.Selection != "Na`Vi" {
		t.Fatalf("selection=%q", target.Selection)
	}
	if !containsString(target.SelectionAliases, "Natus Vincere") {
		t.Fatalf("selection aliases=%v want standard team alias", target.SelectionAliases)
	}
}

func TestRaybetClickJavaScriptContainsTargetFields(t *testing.T) {
	js, err := raybetClickJavaScript(RaybetBetSlipTarget{
		ScopeLabel: "地图1",
		Market:     "第一手枪局获胜者",
		Selection:  "G2 Esports",
		Odds:       1.88,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"地图1", "第一手枪局获胜者", "G2 Esports", "button.odds-button"} {
		if !strings.Contains(js, want) {
			t.Fatalf("generated js missing %q", want)
		}
	}
	for _, want := range []string{"hasTargetScope", "stageMatches", "fullScope"} {
		if !strings.Contains(js, want) {
			t.Fatalf("generated js missing scope guard %q", want)
		}
	}
	for _, want := range []string{"optionText", "optionLineText", "odds_mismatch", "ambiguous", "ambiguous_exact_id", "buttonHasRuntimeRef", "familyTextOK", "market_family", "selectionDirect", "resolvedCandidates.length !== 1"} {
		if !strings.Contains(js, want) {
			t.Fatalf("generated js missing strict selector guard %q", want)
		}
	}
}

func TestRaybetVerifyJavaScriptRequiresMatchedLine(t *testing.T) {
	js, err := raybetVerifyJavaScript(RaybetBetSlipTarget{
		ScopeLabel: "地图3",
		Market:     "第一手枪局获胜者",
		Selection:  "Team Falcons",
		Odds:       1.91,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"matchedLine", "lineHasOdds", "slipLines", "matched_window"} {
		if !strings.Contains(js, want) {
			t.Fatalf("generated verify js missing strict verify guard %q", want)
		}
	}
}

func TestRaybetFillAmountJavaScriptVerifiesTargetAndFillsInput(t *testing.T) {
	js, err := raybetFillAmountJavaScript(RaybetBetSlipTarget{
		ScopeLabel: "地图1",
		Market:     "第一手枪局获胜者",
		Selection:  "FUT Esports",
		Odds:       1.85,
		BetAmount:  388.19,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"target_not_verified", "amount_input_not_found", "contenteditable", "dispatchEvent(new Event(\"input\"", "bet_amount"} {
		if !strings.Contains(js, want) {
			t.Fatalf("generated fill js missing %q", want)
		}
	}
}

func TestRaybetBetSlipValidationRejectsUnsafeInput(t *testing.T) {
	if err := validateRaybetBetSlipRequest(RaybetBetSlipOpenRequest{ProviderMatchID: "38398292", RuntimeRef: "74204869", Odds: 1.88}); err != nil {
		t.Fatal(err)
	}
	for _, req := range []RaybetBetSlipOpenRequest{
		{ProviderMatchID: "38398292;do shell script", RuntimeRef: "74204869"},
		{ProviderMatchID: "38398292", RuntimeRef: "74204869\""},
		{ProviderMatchID: "38398292", RuntimeRef: "74204869", Odds: 999},
	} {
		if err := validateRaybetBetSlipRequest(req); err == nil {
			t.Fatalf("request should be rejected: %+v", req)
		}
	}
}

func TestRaybetMatchURLValidation(t *testing.T) {
	if err := validateRaybetMatchURL("https://www.ray003.com/match/38398292?odds_id=74204869", "https://www.ray003.com"); err != nil {
		t.Fatal(err)
	}
	for _, rawURL := range []string{
		"http://www.ray003.com/match/38398292?odds_id=74204869",
		"https://evil.example/match/38398292?odds_id=74204869",
		"https://www.ray003.com/match/38398292?odds_id=abc",
		"https://www.ray003.com/other/38398292?odds_id=74204869",
	} {
		if err := validateRaybetMatchURL(rawURL, "https://www.ray003.com"); err == nil {
			t.Fatalf("url should be rejected: %s", rawURL)
		}
	}
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
