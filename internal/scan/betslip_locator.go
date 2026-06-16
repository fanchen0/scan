package scan

import "strings"

const (
	betSlipFamilyUnknown      = "unknown"
	betSlipFamilyMatchWinner  = "match_winner"
	betSlipFamilyMapWinner    = "map_winner"
	betSlipFamilyMapHandicap  = "map_handicap"
	betSlipFamilyKillHandicap = "kill_handicap"
	betSlipFamilyTotalMaps    = "total_maps"
	betSlipFamilyTotalRounds  = "total_rounds"
	betSlipFamilyTotalKills   = "total_kills"
	betSlipFamilyCorrectScore = "correct_score"
	betSlipFamilyPistolWinner = "pistol_winner"
	betSlipFamilyFirstBlood   = "first_blood"
	betSlipFamilyFirstBaron   = "first_baron"
	betSlipFamilyFirstDragon  = "first_dragon"
	betSlipFamilyFirstTower   = "first_tower"
	betSlipFamilyOddEvenKills = "odd_even_kills"
)

func betSlipMarketFamily(market RawMarket) string {
	text := strings.ToLower(strings.Join([]string{
		market.StandardBetType,
		market.StandardLabel,
		market.DisplayMarket,
		market.RawMarketSignature,
		market.RawOptionSignature,
		market.ScopeInstanceKey,
		market.SelectionKey,
	}, " "))

	hasAny := func(terms ...string) bool {
		for _, term := range terms {
			if term != "" && strings.Contains(text, strings.ToLower(term)) {
				return true
			}
		}
		return false
	}

	if (strings.Contains(text, "odd/even") || strings.Contains(text, "odd even") || strings.Contains(text, "单双")) && hasAny("kill", "击杀", "杀敌", "round", "回合") {
		return betSlipFamilyOddEvenKills
	}
	if hasAny("first blood", "1st blood", "一血", "首杀") {
		return betSlipFamilyFirstBlood
	}
	if hasAny("baron", "男爵", "大龙", "纳什") {
		return betSlipFamilyFirstBaron
	}
	if hasAny("dragon", "小龙", "飞龙") {
		return betSlipFamilyFirstDragon
	}
	if hasAny("tower", "防御塔", "首塔", "座塔") {
		return betSlipFamilyFirstTower
	}
	if hasAny("pistol", "手枪") {
		return betSlipFamilyPistolWinner
	}
	if hasAny("correct map score", "correct score", "正确地图比分", "正确比分") {
		return betSlipFamilyCorrectScore
	}
	if hasAny("kill handicap", "击杀让分") {
		return betSlipFamilyKillHandicap
	}
	if hasAny("total kills", "kill total", "总击杀", "击杀总数") {
		return betSlipFamilyTotalKills
	}
	if hasAny("total rounds", "round total", "回合总数", "总回合") {
		return betSlipFamilyTotalRounds
	}
	if hasAny("total maps", "地图总数", "总地图") {
		return betSlipFamilyTotalMaps
	}
	if hasAny("handicap", "让分") {
		return betSlipFamilyMapHandicap
	}
	if hasAny("match winner", "比赛获胜者") {
		return betSlipFamilyMatchWinner
	}
	if hasAny("map winner", "地图获胜者") || strings.HasPrefix(strings.ToLower(strings.TrimSpace(market.ScopeInstanceKey)), "map") && hasAny("winner", "获胜者") {
		return betSlipFamilyMapWinner
	}
	if hasAny("winner", "获胜者") {
		return betSlipFamilyMatchWinner
	}
	return betSlipFamilyUnknown
}
