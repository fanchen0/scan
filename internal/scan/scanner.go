package scan

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

const scanStartBuffer = time.Minute
const duplicateTeamSetRisk = "duplicate_team_set_24h"

const (
	StakeSizingTotal       = "total"
	StakeSizingFixedRaybet = "fixed_raybet"
	StakeSizingFixedStake  = "fixed_stake"
)

type StakeSizing struct {
	Mode   string
	Amount float64
}

func BuildScan(assets *AssetIndex, matches []RawMatch, bankroll, minEdgePct float64, allowedDiffMinutes int) ([]MatchedEvent, []WatchItem, []Opportunity) {
	events := MatchEvents(matches, allowedDiffMinutes)
	watch := BuildWatchlist(assets, events, matches)
	opportunities := CalculateOpportunities(watch, assets, bankroll, minEdgePct)
	return events, watch, opportunities
}

func MatchEvents(matches []RawMatch, allowedDiffMinutes int) []MatchedEvent {
	var raybet []RawMatch
	var stake []RawMatch
	for _, match := range matches {
		switch match.Provider {
		case "raybet":
			raybet = append(raybet, match)
		case "stake":
			stake = append(stake, match)
		}
	}
	var events []MatchedEvent
	seen := map[string]bool{}
	for _, rb := range raybet {
		rbIDs, rbNames, rbOK := standardTeamSet(rb.Teams)
		if !rbOK || len(rbIDs) != 2 {
			continue
		}
		for _, st := range stake {
			if NormalizeGameType(rb.GameType) != NormalizeGameType(st.GameType) {
				continue
			}
			stIDs, _, stOK := standardTeamSet(st.Teams)
			if !stOK || !sameIDSet(rbIDs, stIDs) {
				continue
			}
			diff := timeDiffMinutes(rb.StartTime, st.StartTime)
			if allowedDiffMinutes > 0 && diff > allowedDiffMinutes {
				continue
			}
			id := rb.ProviderMatchID + "::" + st.ProviderMatchID
			if seen[id] {
				continue
			}
			seen[id] = true
			risk := "ok"
			if rb.LeagueName != "" && st.LeagueName != "" && NormalizeName(rb.LeagueName) != NormalizeName(st.LeagueName) {
				risk = "league_unverified"
			}
			events = append(events, MatchedEvent{
				ID:                  id,
				GameType:            NormalizeGameType(rb.GameType),
				RaybetMatchID:       rb.ProviderMatchID,
				StakeFixtureID:      st.ProviderMatchID,
				StakeFixtureSlug:    st.ProviderMatchSlug,
				RaybetMatchName:     rb.MatchName,
				StakeMatchName:      st.MatchName,
				RaybetLeague:        rb.LeagueName,
				StakeLeague:         st.LeagueName,
				StakeLeagueAlias:    st.LeagueAlias,
				StakeSportSlug:      st.ProviderSportSlug,
				StakeCategorySlug:   st.ProviderCategorySlug,
				StakeTournamentSlug: st.ProviderTournamentSlug,
				StakeURL:            st.ProviderURL,
				RaybetStartTime:     rb.StartTime,
				StakeStartTime:      st.StartTime,
				TimeDiffMinutes:     diff,
				OrderRelation:       orderRelation(rb.Teams, st.Teams),
				StandardTeamIDs:     rbIDs,
				StandardTeamNames:   rbNames,
				Risk:                risk,
			})
		}
	}
	markDuplicateTeamSetRisk(events)
	sort.Slice(events, func(i, j int) bool {
		if events[i].GameType == events[j].GameType {
			return events[i].RaybetStartTime.Before(events[j].RaybetStartTime)
		}
		return events[i].GameType < events[j].GameType
	})
	return events
}

func markDuplicateTeamSetRisk(events []MatchedEvent) {
	counts := map[string]int{}
	for _, event := range events {
		counts[matchedEventTeamSetKey(event)]++
	}
	for i := range events {
		if counts[matchedEventTeamSetKey(events[i])] > 1 {
			events[i].Risk = duplicateTeamSetRisk
		}
	}
}

func matchedEventTeamSetKey(event MatchedEvent) string {
	ids := make([]string, 0, len(event.StandardTeamIDs))
	for _, id := range event.StandardTeamIDs {
		ids = append(ids, strconv.FormatInt(id, 10))
	}
	return NormalizeGameType(event.GameType) + "::" + strings.Join(ids, ",")
}

func BuildWatchlist(assets *AssetIndex, events []MatchedEvent, matches []RawMatch) []WatchItem {
	return BuildWatchlistAt(assets, events, matches, time.Now(), scanStartBuffer)
}

func BuildWatchlistAt(assets *AssetIndex, events []MatchedEvent, matches []RawMatch, now time.Time, startBuffer time.Duration) []WatchItem {
	matchByProvider := map[string]RawMatch{}
	for _, match := range matches {
		matchByProvider[match.Provider+"::"+match.ProviderMatchID] = match
	}
	var watch []WatchItem
	seen := map[string]bool{}
	for _, event := range events {
		if event.Risk == duplicateTeamSetRisk {
			continue
		}
		rb := matchByProvider["raybet::"+event.RaybetMatchID]
		st := matchByProvider["stake::"+event.StakeFixtureID]
		if !isMatchedEventPrematch(rb, st, now, startBuffer) {
			continue
		}
		rbHits := mappedMarkets(assets, rb)
		stHits := mappedMarkets(assets, st)
		rbByOption := groupByOptionScopeLine(scannableMarkets(rbHits))
		stByOption := groupByOptionScopeLine(scannableMarkets(stHits))
		for _, group := range assets.HedgeGroupsForGame(event.GameType) {
			for _, candidate := range watchForGroup(event, group, rbByOption, stByOption) {
				if seen[candidate.ID] {
					continue
				}
				seen[candidate.ID] = true
				watch = append(watch, candidate)
			}
		}
	}
	sort.Slice(watch, func(i, j int) bool {
		if watch[i].MatchedEventID == watch[j].MatchedEventID {
			return watch[i].ID < watch[j].ID
		}
		return watch[i].MatchedEventID < watch[j].MatchedEventID
	})
	return watch
}

func FilterRuntimeWatchlist(events []MatchedEvent, matches []RawMatch, watch []WatchItem, now time.Time, startBuffer time.Duration) ([]WatchItem, RuntimePruneStatus) {
	matchByProvider := map[string]RawMatch{}
	for _, match := range matches {
		matchByProvider[match.Provider+"::"+match.ProviderMatchID] = match
	}
	activeEvent := map[string]bool{}
	for _, event := range events {
		rb := matchByProvider["raybet::"+event.RaybetMatchID]
		st := matchByProvider["stake::"+event.StakeFixtureID]
		activeEvent[event.ID] = isMatchedEventPrematch(rb, st, now, startBuffer)
	}
	var filtered []WatchItem
	removedEvents := map[string]bool{}
	for _, item := range watch {
		if activeEvent[item.MatchedEventID] {
			filtered = append(filtered, item)
			continue
		}
		removedEvents[item.MatchedEventID] = true
	}
	return filtered, RuntimePruneStatus{
		RemovedMatches:   len(removedEvents),
		RemovedWatchlist: len(watch) - len(filtered),
		ActiveWatchlist:  len(filtered),
	}
}

func isMatchedEventPrematch(rb, st RawMatch, now time.Time, startBuffer time.Duration) bool {
	return isRawMatchPrematch(rb, now, startBuffer) && isRawMatchPrematch(st, now, startBuffer)
}

func isRawMatchPrematch(match RawMatch, now time.Time, startBuffer time.Duration) bool {
	if match.Provider == "" || match.ProviderMatchID == "" {
		return false
	}
	if match.StartTime.IsZero() {
		return false
	}
	if !match.StartTime.After(now.Add(startBuffer)) {
		return false
	}
	if !prematchStatusAllowed(match.Status) {
		return false
	}
	if !prematchStatusAllowed(match.RawStatus) {
		return false
	}
	return true
}

func prematchStatusAllowed(status string) bool {
	status = strings.ToLower(strings.TrimSpace(status))
	if status == "" {
		return true
	}
	if contains([]string{
		"live", "inplay", "in-play", "in_play", "running", "started",
		"ended", "finished", "finish", "settled", "resulted", "complete", "completed",
		"closed", "close", "cancelled", "canceled", "suspended", "disabled", "inactive",
	}, status) {
		return false
	}
	return contains([]string{
		"1", "true", "open", "active", "prematch", "pre-match", "pre_match",
		"upcoming", "not_started", "not-started", "not started", "scheduled", "created", "future",
	}, status)
}

func mappedMarkets(assets *AssetIndex, match RawMatch) []RawMarket {
	templates := assets.Templates(match.GameType)
	var out []RawMarket
	for _, raw := range match.Markets {
		if template, ok := FindTemplate(templates, raw); ok {
			mapped := ApplyTemplate(raw, template)
			out = append(out, mapped)
		}
	}
	return out
}

func scannableMarkets(markets []RawMarket) []RawMarket {
	out := make([]RawMarket, 0, len(markets))
	for _, market := range markets {
		if marketScannable(market) {
			out = append(out, market)
		}
	}
	return out
}

func marketScannable(market RawMarket) bool {
	if !market.Available || !isValidDecimalOdds(market.Odds) {
		return false
	}
	return market.Status == "" || isAvailableStatus(market.Status)
}

type optionKey struct {
	optionID int64
	scope    string
	line     string
}

func groupByOptionScopeLine(markets []RawMarket) map[optionKey][]RawMarket {
	out := map[optionKey][]RawMarket{}
	for _, market := range markets {
		key := optionKey{market.StandardMarketOptionID, market.ScopeInstanceKey, market.LineKey}
		out[key] = append(out[key], market)
	}
	return out
}

func watchForGroup(event MatchedEvent, group StandardHedgeGroup, rb, st map[optionKey][]RawMarket) []WatchItem {
	var out []WatchItem
	scopeLines := map[string][2]string{}
	for key := range rb {
		if key.optionID == group.OptionAID || key.optionID == group.OptionBID {
			scopeLines[key.scope+"::"+key.line] = [2]string{key.scope, key.line}
		}
	}
	for key := range st {
		if key.optionID == group.OptionAID || key.optionID == group.OptionBID {
			scopeLines[key.scope+"::"+key.line] = [2]string{key.scope, key.line}
		}
	}
	handledSameOptionScopes := map[string]bool{}
	for _, pair := range scopeLines {
		scope, line := pair[0], pair[1]
		if group.OptionAID == group.OptionBID {
			if handledSameOptionScopes[scope] {
				continue
			}
			handledSameOptionScopes[scope] = true
			for _, rbMarket := range marketsForOptionScope(rb, group.OptionAID, scope) {
				for _, stMarket := range marketsForOptionScope(st, group.OptionAID, scope) {
					if rbMarket.SelectionKey == stMarket.SelectionKey {
						continue
					}
					if isHandicapMarket(rbMarket, stMarket) {
						if !oppositeLineKeys(rbMarket.LineKey, stMarket.LineKey) {
							continue
						}
					} else if rbMarket.LineKey != stMarket.LineKey {
						continue
					}
					line := watchPairLineKey(rbMarket.LineKey, stMarket.LineKey)
					out = append(out, newWatchItem(event, group, rbMarket.StandardMarketOptionID, scope, line, rbMarket.SelectionKey+"::"+stMarket.SelectionKey, &rbMarket, &stMarket))
				}
			}
			continue
		}
		for _, rbMarket := range rb[optionKey{group.OptionAID, scope, line}] {
			for _, stMarket := range st[optionKey{group.OptionBID, scope, line}] {
				out = append(out, newWatchItem(event, group, group.OptionAID, scope, line, "a_vs_b", &rbMarket, &stMarket))
			}
		}
		for _, rbMarket := range rb[optionKey{group.OptionBID, scope, line}] {
			for _, stMarket := range st[optionKey{group.OptionAID, scope, line}] {
				out = append(out, newWatchItem(event, group, group.OptionBID, scope, line, "b_vs_a", &rbMarket, &stMarket))
			}
		}
	}
	return out
}

func marketsForOptionScope(markets map[optionKey][]RawMarket, optionID int64, scope string) []RawMarket {
	var out []RawMarket
	for key, items := range markets {
		if key.optionID == optionID && key.scope == scope {
			out = append(out, items...)
		}
	}
	return out
}

func isHandicapMarket(markets ...RawMarket) bool {
	for _, market := range markets {
		if strings.EqualFold(strings.TrimSpace(market.StandardBetType), "handicap") {
			return true
		}
		text := strings.ToLower(market.StandardLabel + " " + market.RawMarketSignature + " " + market.DisplayMarket)
		if strings.Contains(text, "handicap") || strings.Contains(text, "让分") {
			return true
		}
	}
	return false
}

func oppositeLineKeys(a, b string) bool {
	left, ok := parseLineKey(a)
	if !ok {
		return false
	}
	right, ok := parseLineKey(b)
	if !ok {
		return false
	}
	if math.Abs(left) < 0.000001 || math.Abs(right) < 0.000001 {
		return false
	}
	return math.Abs(left+right) < 0.000001
}

func parseLineKey(value string) (float64, bool) {
	text := strings.TrimSpace(value)
	if text == "" || text == "none" || text == "missing" {
		return 0, false
	}
	parsed, err := strconv.ParseFloat(strings.TrimPrefix(text, "+"), 64)
	if err != nil {
		return 0, false
	}
	return parsed, true
}

func watchPairLineKey(rbLine, stLine string) string {
	if rbLine == stLine {
		return rbLine
	}
	return rbLine + " / " + stLine
}

func newWatchItem(event MatchedEvent, group StandardHedgeGroup, optionID int64, scope, line, selection string, rb, st *RawMarket) WatchItem {
	id := strings.Join([]string{event.ID, strconv.FormatInt(group.ID, 10), scope, line, selection}, "::")
	return WatchItem{
		ID:                     id,
		MatchedEventID:         event.ID,
		GameType:               event.GameType,
		HedgeGroupID:           group.ID,
		HedgeGroupName:         group.Name,
		StandardMarketOptionID: optionID,
		ScopeInstanceKey:       scope,
		LineKey:                line,
		SelectionKey:           selection,
		Raybet:                 rb,
		Stake:                  st,
		ScanReady:              rb != nil && st != nil,
	}
}

func CalculateOpportunities(watch []WatchItem, assets *AssetIndex, bankroll, minEdgePct float64) []Opportunity {
	return CalculateOpportunitiesWithSizing(watch, assets, StakeSizing{Mode: StakeSizingTotal, Amount: bankroll}, minEdgePct)
}

func CalculateOpportunitiesWithSizing(watch []WatchItem, assets *AssetIndex, sizing StakeSizing, minEdgePct float64) []Opportunity {
	return calculateOpportunityRows(watch, normalizeStakeSizing(sizing), minEdgePct, true)
}

func CalculateOpportunityCandidates(watch []WatchItem, bankroll, minEdgePct float64) []Opportunity {
	return CalculateOpportunityCandidatesWithSizing(watch, StakeSizing{Mode: StakeSizingTotal, Amount: bankroll}, minEdgePct)
}

func CalculateOpportunityCandidatesWithSizing(watch []WatchItem, sizing StakeSizing, minEdgePct float64) []Opportunity {
	return calculateOpportunityRows(watch, normalizeStakeSizing(sizing), minEdgePct, false)
}

func calculateOpportunityRows(watch []WatchItem, sizing StakeSizing, minEdgePct float64, positiveOnly bool) []Opportunity {
	var out []Opportunity
	for _, item := range watch {
		if item.Raybet == nil || item.Stake == nil || !item.Raybet.Available || !item.Stake.Available {
			continue
		}
		rbOdds := item.Raybet.Odds
		stOdds := item.Stake.Odds
		if rbOdds <= 1 || stOdds <= 1 {
			continue
		}
		implied := (1 / rbOdds) + (1 / stOdds)
		edge := (1 - implied) * 100
		rbStake, stStake, totalStake, expectedReturn, profit := CalculateStakeSizingWithRaybetLimit(sizing, rbOdds, stOdds, *item.Raybet)
		opp := Opportunity{
			ID:               item.ID,
			MatchedEventID:   item.MatchedEventID,
			GameType:         item.GameType,
			HedgeGroupID:     item.HedgeGroupID,
			HedgeGroupName:   item.HedgeGroupName,
			ScopeInstanceKey: item.ScopeInstanceKey,
			LineKey:          item.LineKey,
			Orientation:      item.SelectionKey,
			Raybet:           *item.Raybet,
			Stake:            *item.Stake,
			ImpliedSum:       round6(implied),
			EdgePct:          round4(edge),
			IsOpportunity:    edge >= minEdgePct && implied < 1,
			Bankroll:         round4(totalStake),
			SizingMode:       sizing.Mode,
			SizingAmount:     round4(sizing.Amount),
			TotalStake:       round4(totalStake),
			RaybetStake:      round4(rbStake),
			StakeStake:       round4(stStake),
			ExpectedReturn:   round4(expectedReturn),
			ExpectedProfit:   round4(profit),
			UpdatedAt:        time.Now(),
		}
		if (positiveOnly && opp.IsOpportunity) || (!positiveOnly && edge >= minEdgePct) {
			out = append(out, opp)
		}
	}
	return out
}

func normalizeStakeSizing(sizing StakeSizing) StakeSizing {
	if sizing.Mode == "" {
		sizing.Mode = StakeSizingTotal
	}
	return sizing
}

func SplitStake(bankroll, rbOdds, stOdds float64) (float64, float64, float64, float64) {
	rbStake, stStake, _, ret, profit := CalculateStakeSizing(StakeSizing{Mode: StakeSizingTotal, Amount: bankroll}, rbOdds, stOdds)
	return rbStake, stStake, ret, profit
}

func CalculateStakeSizing(sizing StakeSizing, rbOdds, stOdds float64) (float64, float64, float64, float64, float64) {
	sizing = normalizeStakeSizing(sizing)
	amount := sizing.Amount
	if amount <= 0 || rbOdds <= 1 || stOdds <= 1 {
		return 0, 0, 0, 0, 0
	}
	var rbStake, stStake float64
	switch sizing.Mode {
	case StakeSizingFixedRaybet:
		rbStake = amount
		stStake = rbStake * rbOdds / stOdds
	case StakeSizingFixedStake:
		stStake = amount
		rbStake = stStake * stOdds / rbOdds
	default:
		rbStake = amount * (1 / rbOdds) / ((1 / rbOdds) + (1 / stOdds))
		stStake = amount - rbStake
	}
	totalStake := rbStake + stStake
	ret := math.Min(rbStake*rbOdds, stStake*stOdds)
	return rbStake, stStake, totalStake, ret, ret - totalStake
}

func CalculateStakeSizingWithRaybetLimit(sizing StakeSizing, rbOdds, stOdds float64, raybet RawMarket) (float64, float64, float64, float64, float64) {
	rbStake, stStake, _, _, _ := CalculateStakeSizing(sizing, rbOdds, stOdds)
	if maxStake := raybetMaxStakeForSizing(raybet); maxStake > 0 && rbStake > maxStake {
		rbStake = maxStake
		stStake = rbStake * rbOdds / stOdds
	}
	totalStake := rbStake + stStake
	ret := math.Min(rbStake*rbOdds, stStake*stOdds)
	return rbStake, stStake, totalStake, ret, ret - totalStake
}

func raybetMaxStakeForSizing(market RawMarket) float64 {
	if !strings.EqualFold(market.Provider, "raybet") || market.MaxStake <= 0 {
		return 0
	}
	currency := strings.TrimSpace(market.LimitCurrency)
	if currency != "" && !strings.EqualFold(currency, "CNY") {
		return 0
	}
	return market.MaxStake
}

func ValidStakeSizingMode(mode string) bool {
	switch mode {
	case StakeSizingTotal, StakeSizingFixedRaybet, StakeSizingFixedStake:
		return true
	default:
		return false
	}
}

func standardTeamSet(teams []RawTeam) ([]int64, []string, bool) {
	var ids []int64
	var names []string
	for _, team := range teams {
		if team.StandardTeamID <= 0 {
			return nil, nil, false
		}
		ids = append(ids, team.StandardTeamID)
		names = append(names, team.StandardName)
	}
	if len(ids) != 2 {
		return nil, nil, false
	}
	if ids[0] > ids[1] {
		ids[0], ids[1] = ids[1], ids[0]
		names[0], names[1] = names[1], names[0]
	}
	return ids, names, true
}

func sameIDSet(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func orderRelation(a, b []RawTeam) string {
	if len(a) < 2 || len(b) < 2 {
		return "unknown"
	}
	if a[0].StandardTeamID == b[0].StandardTeamID && a[1].StandardTeamID == b[1].StandardTeamID {
		return "same_order"
	}
	if a[0].StandardTeamID == b[1].StandardTeamID && a[1].StandardTeamID == b[0].StandardTeamID {
		return "reverse_order"
	}
	return "unknown"
}

func timeDiffMinutes(a, b time.Time) int {
	if a.IsZero() || b.IsZero() {
		return 0
	}
	diff := a.Sub(b)
	if diff < 0 {
		diff = -diff
	}
	return int(diff.Minutes())
}

func UpdateWatchWithMarket(watch []WatchItem, market RawMarket) []WatchItem {
	for i := range watch {
		if watch[i].Raybet != nil && market.Provider == "raybet" &&
			watch[i].Raybet.ProviderMatchID == market.ProviderMatchID && watch[i].Raybet.RuntimeRef == market.RuntimeRef {
			watch[i].Raybet = &market
		}
		if watch[i].Stake != nil && market.Provider == "stake" &&
			watch[i].Stake.ProviderMatchID == market.ProviderMatchID && watch[i].Stake.RuntimeRef == market.RuntimeRef {
			watch[i].Stake = &market
		}
	}
	return watch
}

func ApplyLiveMarkets(watch []WatchItem, live map[string]RawMarket) []WatchItem {
	for i := range watch {
		if watch[i].Raybet != nil {
			if market, ok := live[liveMarketKey(watch[i].Raybet.Provider, watch[i].Raybet.ProviderMatchID, watch[i].Raybet.RuntimeRef)]; ok {
				merged := mergeLiveMarket(*watch[i].Raybet, market)
				watch[i].Raybet = &merged
			}
		}
		if watch[i].Stake != nil {
			if market, ok := live[liveMarketKey(watch[i].Stake.Provider, watch[i].Stake.ProviderMatchID, watch[i].Stake.RuntimeRef)]; ok {
				merged := mergeLiveMarket(*watch[i].Stake, market)
				watch[i].Stake = &merged
			}
		}
	}
	return watch
}

func mergeLiveMarket(base, live RawMarket) RawMarket {
	base.Odds = live.Odds
	base.Available = live.Available
	if live.Status != "" {
		base.Status = live.Status
	}
	if live.LastUpdate != "" {
		base.LastUpdate = live.LastUpdate
	}
	if live.MinStake > 0 {
		base.MinStake = live.MinStake
	}
	if live.MaxStake > 0 {
		base.MaxStake = live.MaxStake
	}
	if live.LimitCurrency != "" {
		base.LimitCurrency = live.LimitCurrency
	}
	if !live.UpdatedAt.IsZero() {
		base.UpdatedAt = live.UpdatedAt
	}
	return base
}

func watchDebugKey(item WatchItem) string {
	return fmt.Sprintf("%s %s %s %s", item.MatchedEventID, item.HedgeGroupName, item.ScopeInstanceKey, item.LineKey)
}
