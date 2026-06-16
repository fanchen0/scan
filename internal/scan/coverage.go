package scan

import (
	"sort"
	"strconv"
	"strings"
	"time"
)

func BuildCoverageDiagnostics(assets *AssetIndex, matches []RawMatch, allowedDiffMinutes int) CoverageDiagnostics {
	diag := CoverageDiagnostics{
		GeneratedAt:       time.Now(),
		AssetsLoaded:      assets != nil,
		ByProvider:        map[string]CoverageProvider{},
		ByGame:            map[string]CoverageGame{},
		HedgeGroupsByGame: map[string]int{},
	}
	if assets != nil {
		diag.AssetGeneratedAt = assets.Snapshot.GeneratedAt
		for game, groups := range assets.HedgeGroupsByGame {
			diag.HedgeGroupsByGame[game] = len(groups)
		}
	}

	teamGaps := map[string]*CoverageTeamGap{}
	rawMarketsByProviderGame := map[string]int{}
	teamMappedKeysByProvider := map[string][]teamMappedMatchRef{}
	for _, match := range matches {
		game := NormalizeGameType(match.GameType)
		diag.RawMatches++
		diag.RawMarkets += len(match.Markets)
		addProvider(&diag, match.Provider, func(item *CoverageProvider) {
			item.RawMatches++
			item.RawMarkets += len(match.Markets)
		})
		addGame(&diag, game, func(item *CoverageGame) {
			item.RawMatches++
			item.RawMarkets += len(match.Markets)
		})
		rawMarketsByProviderGame[match.Provider+"::"+game] += len(match.Markets)
		if ids, _, ok := standardTeamSet(match.Teams); ok {
			diag.TeamMappedMatches++
			key := teamSetKey(ids)
			teamMappedKeysByProvider[match.Provider] = append(teamMappedKeysByProvider[match.Provider], teamMappedMatchRef{match: match, game: game, teamSetKey: key, ids: ids})
			addProvider(&diag, match.Provider, func(item *CoverageProvider) { item.TeamMappedMatches++ })
			addGame(&diag, game, func(item *CoverageGame) { item.TeamMappedMatches++ })
			continue
		}
		for _, team := range match.Teams {
			if team.StandardTeamID > 0 {
				continue
			}
			key := strings.Join([]string{team.Provider, game, team.ProviderTeamKey, team.Name}, "::")
			gap := teamGaps[key]
			if gap == nil {
				gap = &CoverageTeamGap{
					Provider:        team.Provider,
					GameType:        game,
					ProviderTeamKey: team.ProviderTeamKey,
					ProviderTeamID:  team.ProviderTeamID,
					Name:            team.Name,
				}
				teamGaps[key] = gap
			}
			gap.Matches++
		}
	}

	events := MatchEvents(matches, allowedDiffMinutes)
	watch := BuildWatchlist(assets, events, matches)
	diag.MatchedEvents = len(events)
	diag.Watchlist = len(watch)
	for _, item := range watch {
		if item.ScanReady {
			diag.ScanReadyWatchlist++
		}
		addGame(&diag, item.GameType, func(game *CoverageGame) { game.WatchItems++ })
		if item.Raybet != nil {
			addProvider(&diag, "raybet", func(provider *CoverageProvider) { provider.WatchItems++ })
		}
		if item.Stake != nil {
			addProvider(&diag, "stake", func(provider *CoverageProvider) { provider.WatchItems++ })
		}
	}
	for _, event := range events {
		addGame(&diag, event.GameType, func(item *CoverageGame) { item.MatchedEvents++ })
	}

	diag.UnmappedTeams = topTeamGaps(teamGaps, 20)
	diag.UnmatchedTeamMappedMatches = unmatchedTeamMappedMatches(teamMappedKeysByProvider, 20)
	addMarketCoverage(&diag, assets, events, matches)
	return diag
}

type teamMappedMatchRef struct {
	match      RawMatch
	game       string
	teamSetKey string
	ids        []int64
}

func addMarketCoverage(diag *CoverageDiagnostics, assets *AssetIndex, events []MatchedEvent, matches []RawMatch) {
	if assets == nil {
		return
	}
	matchByProvider := map[string]RawMatch{}
	for _, match := range matches {
		matchByProvider[match.Provider+"::"+match.ProviderMatchID] = match
	}
	unmapped := map[string]*CoverageMarketSignatureGap{}
	nonHedge := map[string]*CoverageMarketSignatureGap{}
	for _, event := range events {
		for _, match := range []RawMatch{
			matchByProvider["raybet::"+event.RaybetMatchID],
			matchByProvider["stake::"+event.StakeFixtureID],
		} {
			templates := assets.Templates(match.GameType)
			for _, raw := range match.Markets {
				game := NormalizeGameType(raw.GameType)
				diag.MatchedEventMarkets++
				addProvider(diag, raw.Provider, func(item *CoverageProvider) { item.MatchedEventMarkets++ })
				addGame(diag, game, func(item *CoverageGame) { item.MatchedEventMarkets++ })
				template, ok := FindTemplate(templates, raw)
				if !ok {
					upsertMarketGap(unmapped, raw, 0, "")
					continue
				}
				mapped := ApplyTemplate(raw, template)
				label := mapped.StandardLabel
				if label == "" && template.Option != nil {
					label = template.Option.DisplayName
				}
				diag.SignatureMappedMarkets++
				addProvider(diag, raw.Provider, func(item *CoverageProvider) { item.SignatureMappedMarkets++ })
				addGame(diag, game, func(item *CoverageGame) { item.SignatureMappedMarkets++ })
				if assets.HedgeOptionIDs[mapped.StandardMarketOptionID] {
					diag.HedgeOptionMarkets++
					addProvider(diag, raw.Provider, func(item *CoverageProvider) { item.HedgeOptionMarkets++ })
					addGame(diag, game, func(item *CoverageGame) { item.HedgeOptionMarkets++ })
					continue
				}
				diag.SignatureMappedNonHedge++
				upsertMarketGap(nonHedge, raw, mapped.StandardMarketOptionID, label)
			}
		}
	}
	diag.UnmappedMarketSignatures = topMarketGaps(unmapped, 30)
	diag.SignatureMappedNonHedgeTop = topMarketGaps(nonHedge, 20)
}

func addProvider(diag *CoverageDiagnostics, provider string, fn func(*CoverageProvider)) {
	item := diag.ByProvider[provider]
	fn(&item)
	diag.ByProvider[provider] = item
}

func addGame(diag *CoverageDiagnostics, game string, fn func(*CoverageGame)) {
	item := diag.ByGame[game]
	fn(&item)
	diag.ByGame[game] = item
}

func upsertMarketGap(items map[string]*CoverageMarketSignatureGap, raw RawMarket, optionID int64, label string) {
	game := NormalizeGameType(raw.GameType)
	key := strings.Join([]string{
		raw.Provider,
		game,
		raw.RawScopeSignature,
		raw.RawMarketSignature,
		raw.RawOptionSignature,
		strconv.FormatInt(optionID, 10),
	}, "::")
	item := items[key]
	if item == nil {
		item = &CoverageMarketSignatureGap{
			Provider:           raw.Provider,
			GameType:           game,
			RawScopeSignature:  raw.RawScopeSignature,
			RawMarketSignature: raw.RawMarketSignature,
			RawOptionSignature: raw.RawOptionSignature,
			DisplayMarket:      raw.DisplayMarket,
			StandardOptionID:   optionID,
			StandardLabel:      label,
		}
		items[key] = item
	}
	item.Count++
}

func topTeamGaps(items map[string]*CoverageTeamGap, limit int) []CoverageTeamGap {
	out := make([]CoverageTeamGap, 0, len(items))
	for _, item := range items {
		out = append(out, *item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Matches == out[j].Matches {
			return out[i].Provider+out[i].GameType+out[i].Name < out[j].Provider+out[j].GameType+out[j].Name
		}
		return out[i].Matches > out[j].Matches
	})
	if len(out) > limit {
		return out[:limit]
	}
	return out
}

func topMarketGaps(items map[string]*CoverageMarketSignatureGap, limit int) []CoverageMarketSignatureGap {
	out := make([]CoverageMarketSignatureGap, 0, len(items))
	for _, item := range items {
		out = append(out, *item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count == out[j].Count {
			return out[i].Provider+out[i].GameType+out[i].DisplayMarket < out[j].Provider+out[j].GameType+out[j].DisplayMarket
		}
		return out[i].Count > out[j].Count
	})
	if len(out) > limit {
		return out[:limit]
	}
	return out
}

func unmatchedTeamMappedMatches(byProvider map[string][]teamMappedMatchRef, limit int) []CoverageMatchGap {
	var out []CoverageMatchGap
	for _, provider := range []string{"raybet", "stake"} {
		otherProvider := "stake"
		if provider == "stake" {
			otherProvider = "raybet"
		}
		otherSets := map[string]bool{}
		for _, item := range byProvider[otherProvider] {
			otherSets[item.game+"::"+item.teamSetKey] = true
		}
		for _, item := range byProvider[provider] {
			if otherSets[item.game+"::"+item.teamSetKey] {
				continue
			}
			out = append(out, CoverageMatchGap{
				Provider:        provider,
				GameType:        item.game,
				ProviderMatchID: item.match.ProviderMatchID,
				MatchName:       item.match.MatchName,
				LeagueName:      item.match.LeagueName,
				StartTime:       item.match.StartTime.Format(time.RFC3339),
				StandardTeamIDs: append([]int64(nil), item.ids...),
				Reason:          "no_same_standard_team_set_on_other_provider",
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].GameType == out[j].GameType {
			return out[i].StartTime < out[j].StartTime
		}
		return out[i].GameType < out[j].GameType
	})
	if len(out) > limit {
		return out[:limit]
	}
	return out
}

func teamSetKey(ids []int64) string {
	copyIDs := append([]int64(nil), ids...)
	sort.Slice(copyIDs, func(i, j int) bool { return copyIDs[i] < copyIDs[j] })
	parts := make([]string, 0, len(copyIDs))
	for _, id := range copyIDs {
		parts = append(parts, strconv.FormatInt(id, 10))
	}
	return strings.Join(parts, ",")
}
