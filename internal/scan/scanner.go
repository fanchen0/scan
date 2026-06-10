package scan

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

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
				ID:                id,
				GameType:          NormalizeGameType(rb.GameType),
				RaybetMatchID:     rb.ProviderMatchID,
				StakeFixtureID:    st.ProviderMatchID,
				RaybetMatchName:   rb.MatchName,
				StakeMatchName:    st.MatchName,
				RaybetLeague:      rb.LeagueName,
				StakeLeague:       st.LeagueName,
				RaybetStartTime:   rb.StartTime,
				StakeStartTime:    st.StartTime,
				TimeDiffMinutes:   diff,
				OrderRelation:     orderRelation(rb.Teams, st.Teams),
				StandardTeamIDs:   rbIDs,
				StandardTeamNames: rbNames,
				Risk:              risk,
			})
		}
	}
	sort.Slice(events, func(i, j int) bool {
		if events[i].GameType == events[j].GameType {
			return events[i].RaybetStartTime.Before(events[j].RaybetStartTime)
		}
		return events[i].GameType < events[j].GameType
	})
	return events
}

func BuildWatchlist(assets *AssetIndex, events []MatchedEvent, matches []RawMatch) []WatchItem {
	matchByProvider := map[string]RawMatch{}
	for _, match := range matches {
		matchByProvider[match.Provider+"::"+match.ProviderMatchID] = match
	}
	var watch []WatchItem
	seen := map[string]bool{}
	for _, event := range events {
		rb := matchByProvider["raybet::"+event.RaybetMatchID]
		st := matchByProvider["stake::"+event.StakeFixtureID]
		rbHits := mappedMarkets(assets, rb)
		stHits := mappedMarkets(assets, st)
		rbByOption := groupByOptionScopeLine(rbHits)
		stByOption := groupByOptionScopeLine(stHits)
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
	for _, pair := range scopeLines {
		scope, line := pair[0], pair[1]
		if group.OptionAID == group.OptionBID {
			for _, rbMarket := range rb[optionKey{group.OptionAID, scope, line}] {
				for _, stMarket := range st[optionKey{group.OptionAID, scope, line}] {
					if rbMarket.SelectionKey == stMarket.SelectionKey {
						continue
					}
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
		rbStake, stStake, expectedReturn, profit := SplitStake(bankroll, rbOdds, stOdds)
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
			Bankroll:         bankroll,
			RaybetStake:      round4(rbStake),
			StakeStake:       round4(stStake),
			ExpectedReturn:   round4(expectedReturn),
			ExpectedProfit:   round4(profit),
			UpdatedAt:        time.Now(),
		}
		if opp.IsOpportunity {
			out = append(out, opp)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].EdgePct == out[j].EdgePct {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].EdgePct > out[j].EdgePct
	})
	return out
}

func SplitStake(bankroll, rbOdds, stOdds float64) (float64, float64, float64, float64) {
	if bankroll <= 0 || rbOdds <= 1 || stOdds <= 1 {
		return 0, 0, 0, 0
	}
	rbStake := bankroll * (1 / rbOdds) / ((1 / rbOdds) + (1 / stOdds))
	stStake := bankroll - rbStake
	ret := math.Min(rbStake*rbOdds, stStake*stOdds)
	return rbStake, stStake, ret, ret - bankroll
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
		return "reversed_order"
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

func watchDebugKey(item WatchItem) string {
	return fmt.Sprintf("%s %s %s %s", item.MatchedEventID, item.HedgeGroupName, item.ScopeInstanceKey, item.LineKey)
}
