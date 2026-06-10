package scan

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
)

type AssetIndex struct {
	Snapshot          ExportSnapshot
	TeamsByID         map[int64]StandardTeam
	TeamMappings      map[string]ProviderTeamMapping
	MarketsByID       map[int64]StandardMarket
	OptionsByID       map[int64]StandardMarketOption
	Signatures        []ProviderSignatureMapping
	HedgeGroups       []StandardHedgeGroup
	HedgeOptionIDs    map[int64]bool
	HedgeGroupsByGame map[string][]StandardHedgeGroup
	SignatureByGame   map[string][]ProviderSignatureMapping
	mu                sync.RWMutex
}

func LoadAssets(path string) (*AssetIndex, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var snapshot ExportSnapshot
	if err := json.Unmarshal(body, &snapshot); err != nil {
		return nil, err
	}
	if snapshot.SchemaVersion != "bzh.standardization.v2" {
		return nil, fmt.Errorf("unsupported schema_version %q", snapshot.SchemaVersion)
	}
	if !snapshot.ReadyForScan {
		return nil, fmt.Errorf("export is not ready_for_scan: %v", snapshot.BlockingMissing)
	}
	if len(snapshot.Tables.ProviderTeamMappings) == 0 {
		return nil, errors.New("export has no provider_team_mappings")
	}
	if len(snapshot.Tables.ProviderSignatureMappings) == 0 {
		return nil, errors.New("export has no provider_signature_mappings")
	}
	if len(snapshot.Tables.StandardHedgeGroups) == 0 {
		return nil, errors.New("export has no standard_hedge_groups")
	}

	idx := &AssetIndex{
		Snapshot:          snapshot,
		TeamsByID:         map[int64]StandardTeam{},
		TeamMappings:      map[string]ProviderTeamMapping{},
		MarketsByID:       map[int64]StandardMarket{},
		OptionsByID:       map[int64]StandardMarketOption{},
		HedgeOptionIDs:    map[int64]bool{},
		HedgeGroupsByGame: map[string][]StandardHedgeGroup{},
		SignatureByGame:   map[string][]ProviderSignatureMapping{},
	}
	for _, item := range snapshot.Tables.StandardTeams {
		idx.TeamsByID[item.ID] = item
	}
	for _, item := range snapshot.Tables.ProviderTeamMappings {
		item.Provider = strings.ToLower(item.Provider)
		item.GameType = NormalizeGameType(item.GameType)
		if item.StandardTeamName == "" {
			if team, ok := idx.TeamsByID[item.StandardTeamID]; ok {
				item.StandardTeamName = team.DisplayName
			}
		}
		idx.TeamMappings[teamMappingKey(item.Provider, item.GameType, item.ProviderTeamKey)] = item
	}
	for _, item := range snapshot.Tables.StandardMarkets {
		item.GameType = NormalizeGameType(item.GameType)
		idx.MarketsByID[item.ID] = item
	}
	for _, item := range snapshot.Tables.StandardMarketOptions {
		idx.OptionsByID[item.ID] = item
	}
	for _, item := range snapshot.Tables.ProviderSignatureMappings {
		item.Provider = strings.ToLower(item.Provider)
		item.GameType = NormalizeGameType(item.GameType)
		if market, ok := idx.MarketsByID[item.StandardMarketID]; ok {
			copy := market
			item.Market = &copy
		}
		if option, ok := idx.OptionsByID[item.StandardMarketOptionID]; ok {
			copy := option
			item.Option = &copy
		}
		idx.Signatures = append(idx.Signatures, item)
		idx.SignatureByGame[item.GameType] = append(idx.SignatureByGame[item.GameType], item)
	}
	sort.Slice(idx.Signatures, func(i, j int) bool {
		return idx.Signatures[i].ID > idx.Signatures[j].ID
	})
	for game := range idx.SignatureByGame {
		sort.Slice(idx.SignatureByGame[game], func(i, j int) bool {
			return idx.SignatureByGame[game][i].ID > idx.SignatureByGame[game][j].ID
		})
	}
	for _, item := range snapshot.Tables.StandardHedgeGroups {
		item.GameType = NormalizeGameType(item.GameType)
		idx.HedgeGroups = append(idx.HedgeGroups, item)
		idx.HedgeGroupsByGame[item.GameType] = append(idx.HedgeGroupsByGame[item.GameType], item)
		idx.HedgeOptionIDs[item.OptionAID] = true
		idx.HedgeOptionIDs[item.OptionBID] = true
	}
	return idx, nil
}

func (a *AssetIndex) TeamMapping(provider, gameType, providerTeamKey string) (ProviderTeamMapping, bool) {
	if a == nil {
		return ProviderTeamMapping{}, false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	item, ok := a.TeamMappings[teamMappingKey(provider, NormalizeGameType(gameType), providerTeamKey)]
	return item, ok
}

func (a *AssetIndex) Templates(gameType string) []ProviderSignatureMapping {
	if a == nil {
		return nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	items := a.SignatureByGame[NormalizeGameType(gameType)]
	out := make([]ProviderSignatureMapping, len(items))
	copy(out, items)
	return out
}

func (a *AssetIndex) HedgeGroupsForGame(gameType string) []StandardHedgeGroup {
	if a == nil {
		return nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	items := a.HedgeGroupsByGame[NormalizeGameType(gameType)]
	out := make([]StandardHedgeGroup, len(items))
	copy(out, items)
	return out
}

func teamMappingKey(provider, gameType, providerTeamKey string) string {
	return strings.ToLower(strings.TrimSpace(provider)) + "::" + NormalizeGameType(gameType) + "::" + strings.TrimSpace(providerTeamKey)
}
