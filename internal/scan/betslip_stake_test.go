package scan

import (
	"strings"
	"testing"
)

func TestStakeBetSlipTargetFromMarket(t *testing.T) {
	market := RawMarket{
		Provider:               "stake",
		ProviderMatchID:        "fixture-uuid",
		ProviderMatchSlug:      "698050-tdk-young-ninjas",
		ProviderSportSlug:      "counter-strike",
		ProviderCategorySlug:   "international-3",
		ProviderTournamentSlug: "european-pro-league-series-7-t10",
		GameType:               "CS2",
		RuntimeRef:             "matchwinnertwoway::youngninjas::variant=way:two|way=two",
		DisplayMarket:          "Match Winner - Twoway / Young Ninjas",
		ScopeInstanceKey:       "series",
		RawMarketSignature:     "CS2|Match Winner - Twoway|variant,way",
		Odds:                   3.10,
		OptionProviderTeamName: "Young Ninjas",
		MarketUUID:             "market-uuid",
		OutcomeUUID:            "outcome-uuid",
		Specifiers:             "variant=way:two|way=two",
	}
	target := stakeBetSlipTargetFromMarket(market)
	wantURL := "https://stake.com/sports/counter-strike/international-3/european-pro-league-series-7-t10/698050-tdk-young-ninjas"
	if target.URL != wantURL {
		t.Fatalf("url=%q want %q", target.URL, wantURL)
	}
	if target.Market != "Match Winner - Twoway" {
		t.Fatalf("market=%q", target.Market)
	}
	if target.Selection != "Young Ninjas" {
		t.Fatalf("selection=%q", target.Selection)
	}
	if !containsString(target.MarketAliases, "比赛获胜者 - Two 路线") {
		t.Fatalf("market aliases=%v want chinese match winner alias", target.MarketAliases)
	}
	if !containsString(target.ScopeAliases, "比赛") {
		t.Fatalf("scope aliases=%v want match scope alias", target.ScopeAliases)
	}
	if target.MarketUUID != "market-uuid" || target.OutcomeUUID != "outcome-uuid" || target.Specifiers == "" {
		t.Fatalf("runtime ids not preserved: %+v", target)
	}
	if target.SportSlug != "counter-strike" || target.GameType != "CS2" {
		t.Fatalf("sport/game not preserved: %+v", target)
	}
}

func TestStakeBetSlipTargetKeepsHandicapLine(t *testing.T) {
	market := RawMarket{
		Provider:               "stake",
		DisplayMarket:          "Map Handicap / Team Falcons",
		ScopeInstanceKey:       "series",
		LineKey:                "+1.5",
		Odds:                   1.42,
		OptionProviderTeamName: "Team Falcons",
		OptionStandardTeamName: "Team Falcons",
		RawMarketSignature:     "CS2|Map Handicap|variant,way",
	}
	target := stakeBetSlipTargetFromMarket(market)
	if target.Selection != "Team Falcons +1.5" {
		t.Fatalf("selection=%q want Team Falcons +1.5", target.Selection)
	}
	if target.LineKey != "+1.5" {
		t.Fatalf("line_key=%q want +1.5", target.LineKey)
	}
	if target.MarketFamily != betSlipFamilyMapHandicap {
		t.Fatalf("market_family=%q want %q", target.MarketFamily, betSlipFamilyMapHandicap)
	}
	if !containsString(target.SelectionAliases, "Team Falcons (+1.5)") {
		t.Fatalf("selection aliases=%v want handicap alias", target.SelectionAliases)
	}
	if !containsString(target.MarketAliases, "地图让分") {
		t.Fatalf("market aliases=%v want handicap alias", target.MarketAliases)
	}
}

func TestStakeBetSlipTargetDoesNotTurnKillHandicapIntoMapHandicap(t *testing.T) {
	market := RawMarket{
		Provider:               "stake",
		DisplayMarket:          "Kill Handicap / Galions",
		ScopeInstanceKey:       "series",
		LineKey:                "+17.5",
		Odds:                   1.98,
		OptionProviderTeamName: "Galions",
		RawMarketSignature:     "LOL|Kill Handicap|handicap",
	}
	target := stakeBetSlipTargetFromMarket(market)
	if target.MarketFamily != betSlipFamilyKillHandicap {
		t.Fatalf("market_family=%q want %q", target.MarketFamily, betSlipFamilyKillHandicap)
	}
	if containsString(target.MarketAliases, "Map Handicap") {
		t.Fatalf("kill handicap aliases should not include Map Handicap: %v", target.MarketAliases)
	}
	if !containsString(target.MarketAliases, "Kill Handicap") {
		t.Fatalf("kill handicap aliases=%v want Kill Handicap", target.MarketAliases)
	}
}

func TestStakeBetSlipTargetAddsTotalMapsChineseAliases(t *testing.T) {
	market := RawMarket{
		Provider:           "stake",
		DisplayMarket:      "Total Maps / Under 3.5",
		ScopeInstanceKey:   "series",
		Odds:               3.10,
		RawMarketSignature: "LOL|Total Maps|threshold",
	}
	target := stakeBetSlipTargetFromMarket(market)
	if !containsString(target.MarketAliases, "比赛地图数") {
		t.Fatalf("market aliases=%v want 比赛地图数", target.MarketAliases)
	}
	if !containsString(target.SelectionAliases, "小 3.5") {
		t.Fatalf("selection aliases=%v want 小 3.5", target.SelectionAliases)
	}
}

func TestStakeBetSlipTargetAddsOddEvenKillsAliases(t *testing.T) {
	market := RawMarket{
		Provider:               "stake",
		DisplayMarket:          "Map 1 - Odd/Even Kills / Even",
		ScopeInstanceKey:       "map1",
		Odds:                   1.85,
		RawMarketSignature:     "CS2|Map 1 - Odd/Even Kills|map",
		OptionProviderTeamName: "Even",
	}
	target := stakeBetSlipTargetFromMarket(market)
	if target.MarketFamily != betSlipFamilyOddEvenKills {
		t.Fatalf("market_family=%q want %q", target.MarketFamily, betSlipFamilyOddEvenKills)
	}
	if !containsString(target.MarketAliases, "击杀数单双") {
		t.Fatalf("market aliases=%v want 击杀数单双", target.MarketAliases)
	}
	if !containsString(target.SelectionAliases, "双") {
		t.Fatalf("selection aliases=%v want 双", target.SelectionAliases)
	}
}

func TestStakeBetSlipTargetAddsOddEvenRoundsAliases(t *testing.T) {
	market := RawMarket{
		Provider:               "stake",
		DisplayMarket:          "Map 1 - Total Rounds Odd/Even / Odd",
		ScopeInstanceKey:       "map1",
		Odds:                   2.00,
		RawMarketSignature:     "CS2|Map 1 - Total Rounds Odd/Even|map",
		OptionProviderTeamName: "Odd",
	}
	target := stakeBetSlipTargetFromMarket(market)
	if target.MarketFamily != betSlipFamilyOddEvenKills {
		t.Fatalf("market_family=%q want %q", target.MarketFamily, betSlipFamilyOddEvenKills)
	}
	if !containsString(target.MarketAliases, "回合数单双") {
		t.Fatalf("market aliases=%v want 回合数单双", target.MarketAliases)
	}
	if !containsString(target.SelectionAliases, "单") {
		t.Fatalf("selection aliases=%v want 单", target.SelectionAliases)
	}
}

func TestStakeBetSlipTargetAddsPistolRoundChineseAliases(t *testing.T) {
	market := RawMarket{
		Provider:               "stake",
		DisplayMarket:          "Map 2 - Pistol Round 1 Winner / BetBoom Team",
		ScopeInstanceKey:       "map2",
		Odds:                   1.88,
		RawMarketSignature:     "CS2|Map 2 - Pistol Round 1 Winner|map,order,round",
		OptionProviderTeamName: "BetBoom Team",
		OptionStandardTeamName: "BB Team",
		MarketUUID:             "97d01826-30c3-4db4-8884-55aafede1c51",
		OutcomeUUID:            "89127262-30f6-441c-a00e-cbe4293589ef",
	}
	target := stakeBetSlipTargetFromMarket(market)
	if target.MarketFamily != betSlipFamilyPistolWinner {
		t.Fatalf("market_family=%q want %q", target.MarketFamily, betSlipFamilyPistolWinner)
	}
	for _, want := range []string{
		"手枪回合1 获胜者 - 地图 2",
		"第一个手枪局获胜者 - 地图 2",
		"第一手枪局获胜者",
	} {
		if !containsString(target.MarketAliases, want) {
			t.Fatalf("market aliases=%v want %q", target.MarketAliases, want)
		}
	}
	if !containsString(target.SelectionAliases, "BB Team") {
		t.Fatalf("selection aliases=%v want BB Team", target.SelectionAliases)
	}
}

func TestStakeBetSlipTargetAddsFirstBloodAliases(t *testing.T) {
	market := RawMarket{
		Provider:               "stake",
		DisplayMarket:          "Map 1 - 1st Blood / Galions",
		ScopeInstanceKey:       "map1",
		Odds:                   2.05,
		RawMarketSignature:     "LOL|Map 1 - 1st Blood|map",
		OptionProviderTeamName: "Galions",
	}
	target := stakeBetSlipTargetFromMarket(market)
	if target.MarketFamily != betSlipFamilyFirstBlood {
		t.Fatalf("market_family=%q want %q", target.MarketFamily, betSlipFamilyFirstBlood)
	}
	if !containsString(target.MarketAliases, "地图1一血") {
		t.Fatalf("market aliases=%v want 地图1一血", target.MarketAliases)
	}
}

func TestStakeBetSlipTargetAddsObjectiveChineseAliases(t *testing.T) {
	for _, tc := range []struct {
		name        string
		display     string
		family      string
		wantAliases []string
	}{
		{
			name:        "baron",
			display:     "Map 1 - 1st Baron / Solary",
			family:      betSlipFamilyFirstBaron,
			wantAliases: []string{"击杀第一个男爵", "击杀第一条大龙"},
		},
		{
			name:        "dragon",
			display:     "Map 1 - 1st Dragon / Solary",
			family:      betSlipFamilyFirstDragon,
			wantAliases: []string{"击杀第一个小龙", "第一条小龙"},
		},
		{
			name:        "tower",
			display:     "Map 1 - 1st Tower / Solary",
			family:      betSlipFamilyFirstTower,
			wantAliases: []string{"摧毁第一座防御塔", "第一座塔"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := stakeBetSlipTargetFromMarket(RawMarket{
				Provider:               "stake",
				DisplayMarket:          tc.display,
				ScopeInstanceKey:       "map1",
				Odds:                   1.65,
				RawMarketSignature:     "LOL|" + tc.display + "|map",
				OptionProviderTeamName: "Solary",
			})
			if target.MarketFamily != tc.family {
				t.Fatalf("market_family=%q want %q", target.MarketFamily, tc.family)
			}
			for _, want := range tc.wantAliases {
				if !containsString(target.MarketAliases, want) {
					t.Fatalf("market aliases=%v want %q", target.MarketAliases, want)
				}
			}
		})
	}
}

func TestStakeClickJavaScriptContainsTargetGuards(t *testing.T) {
	js, err := stakeClickJavaScript(StakeBetSlipTarget{
		ProviderMatchID:  "fixture-uuid",
		ProviderSlug:     "fixture-slug",
		FixtureProvider:  "oddin",
		MarketUUID:       "market-uuid",
		OutcomeUUID:      "outcome-uuid",
		ScopeKey:         "map1",
		ScopeAliases:     []string{"Map 1", "地图1"},
		Market:           "Map 1 Winner - Twoway",
		MarketAliases:    []string{"地图1获胜者 - Two 路线"},
		Selection:        "Young Ninjas",
		SelectionAliases: []string{"Young Ninjas"},
		LineKey:          "1.5",
		Odds:             3.10,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"scope_tab_switched", "buttonTargetOK", "PointerEvent", "target.selection", "target.market", "oddsMatch", "lineMatches", "Map 1", "data-testid", "tab-map-", "scrollRoots", "primaryScrollRoot", "scrollElementIntoView", "overflowY"} {
		if !strings.Contains(js, want) {
			t.Fatalf("generated js missing %q", want)
		}
	}
	for _, forbidden := range []string{"store.addBet", "store.updateStake", "exact outcome id", "amount_updated"} {
		if strings.Contains(js, forbidden) {
			t.Fatalf("generated js should not use fake store injection %q", forbidden)
		}
	}
}

func TestStakeExactSessionBetJavaScriptUsesOutcomeUUID(t *testing.T) {
	js, err := stakeExactSessionBetJavaScript(StakeBetSlipTarget{
		ProviderMatchID: "fixture-uuid",
		FixtureProvider: "oddin",
		MarketUUID:      "market-uuid",
		OutcomeUUID:     "outcome-uuid",
		SportSlug:       "counter-strike",
		GameType:        "CS2",
		Odds:            1.92,
		BetAmount:       71.99,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"betPrePlacementStore",
		"sessionStorage.setItem",
		"sportBet",
		"outcome-uuid",
		"fixture-uuid",
		"oddin",
		"acceptedOdds",
		"exact_store_ok",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("generated exact js missing %q", want)
		}
	}
}

func TestStakeForceEnglishJavaScriptSetsLanguagePreference(t *testing.T) {
	js, err := stakeForceEnglishJavaScript()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"locale", "language", "i18nextLng", "preferredLanguage", "stake:language", "document.cookie", "sidebar-language-toggle-locale-en", "forced: \"en\""} {
		if !strings.Contains(js, want) {
			t.Fatalf("generated language js missing %q", want)
		}
	}
}

func TestStakeFillAmountJavaScriptVerifiesTargetAndFillsInput(t *testing.T) {
	js, err := stakeFillAmountJavaScript(StakeBetSlipTarget{
		Market:           "Total Maps",
		MarketAliases:    []string{"比赛地图数"},
		Selection:        "Under 3.5",
		SelectionAliases: []string{"小 3.5"},
		Odds:             3.10,
		BetAmount:        33.88,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"target_not_verified", "empty_betslip", "amount_input_not_found", "bet_amount", "dispatchEvent(new InputEvent", "USDT"} {
		if !strings.Contains(js, want) {
			t.Fatalf("generated fill js missing %q", want)
		}
	}
	if strings.Contains(js, "__scanStakeExactClickResult") {
		t.Fatalf("fill js should not trust fake exact store result")
	}
	for _, want := range []string{"betPrePlacementStore", "exact_store_ok", "outcomeId"} {
		if !strings.Contains(js, want) {
			t.Fatalf("generated fill js missing exact store guard %q", want)
		}
	}
}

func TestStakeVerifyJavaScriptUsesExactStore(t *testing.T) {
	js, err := stakeVerifyJavaScript(StakeBetSlipTarget{
		ProviderMatchID: "fixture-uuid",
		FixtureProvider: "oddin",
		OutcomeUUID:     "outcome-uuid",
		Market:          "Map 1 Winner - Twoway",
		Selection:       "illwill",
		Odds:            1.92,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"betPrePlacementStore", "exact_store_ok", "outcome_uuid", "item.outcomeId", "provider_match_id"} {
		if !strings.Contains(js, want) {
			t.Fatalf("generated verify js missing %q", want)
		}
	}
}

func TestStakeBetSlipValidationRejectsUnsafeInput(t *testing.T) {
	if err := validateStakeBetSlipRequest(StakeBetSlipOpenRequest{
		ProviderMatchID: "fixture-uuid",
		RuntimeRef:      "matchwinnertwoway::youngninjas::variant=way:two|way=two",
		Odds:            3.10,
	}); err != nil {
		t.Fatal(err)
	}
	for _, req := range []StakeBetSlipOpenRequest{
		{ProviderMatchID: "fixture-uuid\"do shell script", RuntimeRef: "safe"},
		{ProviderMatchID: "fixture-uuid", RuntimeRef: "market\nref"},
		{ProviderMatchID: "fixture-uuid", RuntimeRef: "safe", Odds: 1000},
	} {
		if err := validateStakeBetSlipRequest(req); err == nil {
			t.Fatalf("request should be rejected: %+v", req)
		}
	}
}

func TestStakeMatchURLValidation(t *testing.T) {
	if err := validateStakeMatchURL("https://stake.com/zh/sports/counter-strike/international-3/tournament/fixture-slug"); err != nil {
		t.Fatal(err)
	}
	if err := validateStakeMatchURL("https://stake.com/sports/counter-strike/international-3/tournament/fixture-slug"); err != nil {
		t.Fatal(err)
	}
	for _, rawURL := range []string{
		"http://stake.com/zh/sports/counter-strike/fixture-slug",
		"https://evil.example/zh/sports/counter-strike/fixture-slug",
		"https://stake.com/account",
		"https://stake.com/zh/sports/counter-strike/fixture-slug?next=evil",
	} {
		if err := validateStakeMatchURL(rawURL); err == nil {
			t.Fatalf("url should be rejected: %s", rawURL)
		}
	}
}
