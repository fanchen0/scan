package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Collector interface {
	Collect(ctx context.Context, assets *AssetIndex) ([]RawMatch, error)
	RefreshStakeFixtures(ctx context.Context, fixtureIDs []string, assets *AssetIndex) ([]RawMatch, error)
}

type HTTPCollector struct {
	cfg        Config
	httpClient *http.Client
}

const maxCollectErrors = 8

type collectErrors struct {
	mu    sync.Mutex
	items []string
}

func (e *collectErrors) Add(format string, args ...any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.items) < maxCollectErrors {
		e.items = append(e.items, fmt.Sprintf(format, args...))
	}
}

func (e *collectErrors) Err(prefix string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.items) == 0 {
		return nil
	}
	return fmt.Errorf("%s: %s", prefix, strings.Join(e.items, "; "))
}

func NewCollector(cfg Config) Collector {
	return &HTTPCollector{cfg: cfg, httpClient: &http.Client{Timeout: maxDuration(cfg.RaybetRequestTimeout, cfg.StakeRequestTimeout)}}
}

func (c *HTTPCollector) Collect(ctx context.Context, assets *AssetIndex) ([]RawMatch, error) {
	if c.cfg.FixtureRaybetJSON != "" || c.cfg.FixtureStakeJSON != "" {
		return c.collectFixtures(assets)
	}
	raybet, rbErr := c.collectRaybet(ctx, assets)
	stake, stErr := c.collectStake(ctx, assets)
	if rbErr != nil || stErr != nil {
		var parts []string
		if rbErr != nil {
			parts = append(parts, "raybet: "+rbErr.Error())
		}
		if stErr != nil {
			parts = append(parts, "stake: "+stErr.Error())
		}
		return nil, fmt.Errorf("collect incomplete, keeping existing runtime data: %s", strings.Join(parts, "; "))
	}
	var all []RawMatch
	all = append(all, raybet...)
	all = append(all, stake...)
	return all, nil
}

func (c *HTTPCollector) RefreshStakeFixtures(ctx context.Context, fixtureIDs []string, assets *AssetIndex) ([]RawMatch, error) {
	if c.cfg.FixtureStakeJSON != "" {
		matches, err := c.collectFixtures(assets)
		if err != nil {
			return nil, err
		}
		want := map[string]bool{}
		for _, id := range fixtureIDs {
			want[id] = true
		}
		var out []RawMatch
		for _, match := range matches {
			if match.Provider == "stake" && (want[match.ProviderMatchID] || want[match.ProviderMatchSlug]) {
				out = append(out, match)
			}
		}
		return out, nil
	}
	var (
		out       []RawMatch
		errs      []string
		failed    int
		requested int
		mu        sync.Mutex
		wg        sync.WaitGroup
		sem       = make(chan struct{}, 6)
	)
	for _, fixtureID := range fixtureIDs {
		fixtureID := fixtureID
		if ctx.Err() != nil {
			break
		}
		requested++
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			requestCtx := ctx
			cancel := func() {}
			if c.cfg.StakePollFixtureTimeout > 0 {
				requestCtx, cancel = context.WithTimeout(ctx, minDuration(c.cfg.StakePollFixtureTimeout, c.cfg.StakeRequestTimeout))
			}
			defer cancel()
			detail, err := c.stakeGet(requestCtx, "/fixtures/"+url.PathEscape(fixtureID))
			if err != nil {
				mu.Lock()
				failed++
				if len(errs) < 5 {
					errs = append(errs, fixtureID+": "+err.Error())
				}
				mu.Unlock()
				return
			}
			if fixtureMap := detailFixture(detail); len(fixtureMap) > 0 && textAny(fixtureMap["slug"]) == "" {
				fixtureMap["slug"] = fixtureID
			}
			c.enrichStakeFixtureWithGraphQL(requestCtx, detail)
			if match, ok := c.parseStakeFixture(detail, assets); ok {
				if match.ProviderMatchSlug == "" {
					match.ProviderMatchSlug = fixtureID
					for i := range match.Markets {
						match.Markets[i].ProviderMatchSlug = fixtureID
					}
				}
				mu.Lock()
				out = append(out, match)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if failed > 0 {
		message := fmt.Sprintf("stake fixture refresh failed for %d/%d fixtures", failed, requested)
		if len(errs) > 0 {
			message += ": " + strings.Join(errs, "; ")
		}
		return out, fmt.Errorf("%s", message)
	}
	return out, nil
}

func (c *HTTPCollector) collectFixtures(assets *AssetIndex) ([]RawMatch, error) {
	var all []RawMatch
	if c.cfg.FixtureRaybetJSON != "" {
		body, err := os.ReadFile(c.cfg.FixtureRaybetJSON)
		if err != nil {
			return nil, err
		}
		var matches []RawMatch
		if err := json.Unmarshal(body, &matches); err != nil {
			return nil, err
		}
		for i := range matches {
			NormalizeRawMatch(&matches[i], assets)
		}
		all = append(all, matches...)
	}
	if c.cfg.FixtureStakeJSON != "" {
		body, err := os.ReadFile(c.cfg.FixtureStakeJSON)
		if err != nil {
			return nil, err
		}
		var matches []RawMatch
		if err := json.Unmarshal(body, &matches); err != nil {
			return nil, err
		}
		for i := range matches {
			NormalizeRawMatch(&matches[i], assets)
		}
		all = append(all, matches...)
	}
	return all, nil
}

func (c *HTTPCollector) collectRaybet(ctx context.Context, assets *AssetIndex) ([]RawMatch, error) {
	gamesPayload, err := c.raybetGet(ctx, "/v2/game", nil)
	if err != nil {
		return nil, err
	}
	gameByID := map[string]map[string]any{}
	for _, game := range resultList(gamesPayload) {
		if id := textAny(game["id"]); id != "" && isRaybetEsport(game) && !isBallGame(game) {
			gameByID[id] = game
		}
	}
	seen := map[string]map[string]any{}
	for _, matchType := range []int{3, 2} {
		var previous string
		for page := 1; page <= c.cfg.RaybetMaxPages; page++ {
			payload, err := c.raybetGet(ctx, "/v2/match", map[string]string{"match_type": strconv.Itoa(matchType), "page": strconv.Itoa(page)})
			if err != nil {
				return nil, fmt.Errorf("raybet match_type=%d page=%d: %w", matchType, page, err)
			}
			list := resultList(payload)
			if len(list) == 0 {
				break
			}
			var ids []string
			for _, item := range list {
				id := textAny(item["id"])
				gameID := textAny(item["game_id"])
				ids = append(ids, id)
				if id == "" || seen[id] != nil {
					continue
				}
				game := gameByID[gameID]
				if game == nil {
					continue
				}
				if asInt(item["status"]) != 1 {
					continue
				}
				seen[id] = item
			}
			key := strings.Join(ids, ",")
			if page > 1 && key != "" && key == previous {
				break
			}
			previous = key
			if len(list) < 30 {
				break
			}
		}
	}
	items := make([]map[string]any, 0, len(seen))
	for _, item := range seen {
		items = append(items, item)
	}
	sort.SliceStable(items, func(i, j int) bool {
		left := textAny(items[i]["start_time"])
		right := textAny(items[j]["start_time"])
		if left != right {
			return left < right
		}
		return textAny(items[i]["id"]) < textAny(items[j]["id"])
	})
	var (
		out  []RawMatch
		mu   sync.Mutex
		wg   sync.WaitGroup
		sem  = make(chan struct{}, 8)
		errs collectErrors
	)
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		item := item
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			matchID := textAny(item["id"])
			gameID := textAny(item["game_id"])
			detail, err := c.raybetGet(ctx, "/v2/odds", map[string]string{"match_id": matchID, "game_id": gameID})
			if err != nil {
				errs.Add("raybet odds match_id=%s game_id=%s: %v", matchID, gameID, err)
				return
			}
			match := mergeRaybetMatchContext(raybetDetailMatch(detail), item)
			raw := c.parseRaybetMatch(match, gameByID[gameID], assets)
			if isRawMatchPrematch(raw, time.Now(), scanStartBuffer) {
				mu.Lock()
				out = append(out, raw)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := errs.Err("raybet detail collection failed"); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].StartTime.Equal(out[j].StartTime) {
			return out[i].StartTime.Before(out[j].StartTime)
		}
		return out[i].ProviderMatchID < out[j].ProviderMatchID
	})
	return out, nil
}

func mergeRaybetMatchContext(detail, listItem map[string]any) map[string]any {
	if len(detail) == 0 {
		return listItem
	}
	out := map[string]any{}
	for k, v := range listItem {
		out[k] = v
	}
	for k, v := range detail {
		out[k] = v
	}
	return out
}

func (c *HTTPCollector) parseRaybetMatch(match, game map[string]any, assets *AssetIndex) RawMatch {
	gameType := NormalizeGameType(firstNonEmpty(textAny(game["short_name"]), textAny(match["game_short_name"]), textAny(game["name"]), textAny(match["game_name"])))
	raw := RawMatch{
		Provider:        "raybet",
		ProviderMatchID: textAny(match["id"]),
		GameType:        gameType,
		LeagueID:        textAny(match["tournament_id"]),
		LeagueName:      textAny(match["tournament_name"]),
		LeagueAlias:     textAny(match["tournament_short_name"]),
		MatchName:       firstNonEmpty(textAny(match["match_name"]), textAny(match["name"])),
		StartTime:       parseAnyTimeInLocation(match["start_time"], time.FixedZone("Asia/Shanghai", 8*60*60)),
		Status:          "prematch",
		RawStatus:       textAny(match["status"]),
	}
	var teamSide = map[string]string{}
	for _, team := range resultList(match["team"]) {
		pos := asInt(team["pos"])
		if pos == 0 {
			pos = len(raw.Teams) + 1
		}
		t := RawTeam{
			Provider:        "raybet",
			GameType:        gameType,
			ProviderTeamKey: RaybetTeamKey(textAny(team["team_id"])),
			ProviderTeamID:  textAny(team["team_id"]),
			Name:            textAny(team["team_name"]),
			Alias:           textAny(team["team_short_name"]),
			Position:        pos,
		}
		if mapping, ok := assets.TeamMapping("raybet", gameType, t.ProviderTeamKey); ok {
			t.StandardTeamID = mapping.StandardTeamID
			t.StandardName = mapping.StandardTeamName
		}
		teamSide[t.ProviderTeamID] = fmt.Sprintf("team_%c", 'a'+pos-1)
		raw.Teams = append(raw.Teams, t)
	}
	for _, odd := range resultList(match["odds"]) {
		teamID := textAny(odd["team_id"])
		optionClass := ClassifyOption(textAny(odd["name"]), textAny(odd["value"]), teamID)
		minStake, maxStake := raybetBetLimits(odd)
		market := RawMarket{
			Provider:           "raybet",
			ProviderMatchID:    raw.ProviderMatchID,
			GameType:           gameType,
			RuntimeRef:         textAny(odd["odds_id"]),
			DisplayMarket:      strings.Join([]string{textAny(odd["match_stage"]), textAny(odd["group_name"]), textAny(odd["name"])}, " / "),
			RawScopeSignature:  textAny(odd["match_stage"]),
			RawMarketSignature: strings.Join([]string{gameType, textAny(odd["match_stage"]), textAny(odd["tag"]), textAny(odd["group_short_name"])}, "|"),
			RawOptionSignature: BuildRaybetOptionSignature(textAny(odd["name"]), textAny(odd["value"]), teamID, optionClass, teamSide),
			Odds:               asFloat(odd["odds"]),
			Available:          asInt(odd["status"]) == 1 && isValidDecimalOdds(asFloat(odd["odds"])),
			Status:             textAny(odd["status"]),
			MinStake:           minStake,
			MaxStake:           maxStake,
			LimitCurrency:      raybetLimitCurrency(minStake, maxStake),
			LastUpdate:         textAny(odd["last_update"]),
			UpdatedAt:          time.Now(),
		}
		if strings.HasPrefix(market.RawOptionSignature, "team|") {
			for _, team := range raw.Teams {
				if team.ProviderTeamID == teamID {
					market.OptionProviderTeamKey = team.ProviderTeamKey
					market.OptionProviderTeamName = team.Name
					market.OptionStandardTeamID = team.StandardTeamID
					market.OptionStandardTeamName = team.StandardName
				}
			}
		}
		market.ScopeInstanceKey = NormalizedScopeKey(market.RawScopeSignature)
		market.SelectionKey = SelectionKey(market)
		raw.Markets = append(raw.Markets, market)
	}
	return raw
}

func raybetBetLimits(odd map[string]any) (float64, float64) {
	var minStake, maxStake float64
	if raw, ok := odd["bet_limit"].([]any); ok {
		if len(raw) > 0 {
			minStake = asFloat(raw[0])
		}
		if len(raw) > 1 {
			maxStake = asFloat(raw[1])
		}
	}
	if minStake <= 0 {
		minStake = asFloat(firstNonEmptyAny(odd["bet_limit_min"], odd["min_bet"], odd["minBet"], odd["min_stake"], odd["minStake"]))
	}
	if maxStake <= 0 {
		maxStake = asFloat(firstNonEmptyAny(odd["bet_limit_max"], odd["max_bet"], odd["maxBet"], odd["max_stake"], odd["maxStake"]))
	}
	return minStake, maxStake
}

func raybetLimitCurrency(minStake, maxStake float64) string {
	if minStake > 0 || maxStake > 0 {
		return "CNY"
	}
	return ""
}

func (c *HTTPCollector) collectStake(ctx context.Context, assets *AssetIndex) ([]RawMatch, error) {
	sportsPayload, err := c.stakeGet(ctx, "/sports")
	if err != nil {
		return nil, err
	}
	var candidates []stakeFixtureCandidate
	allowedStakeSports := stringSet(c.cfg.StakeSportSlugs)
	var listErrs collectErrors
	for _, sport := range stakeList(sportsPayload, "sports") {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !stakeSportCollectible(sport, allowedStakeSports) {
			continue
		}
		sportSlug := textAny(sport["slug"])
		catPayload, err := c.stakeGet(ctx, "/sports/"+url.PathEscape(sportSlug)+"/categories")
		if err != nil {
			listErrs.Add("stake categories sport=%s: %v", sportSlug, err)
			continue
		}
		for _, category := range stakeList(catPayload, "categories") {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			categorySlug := textAny(category["slug"])
			tPayload, err := c.stakeGet(ctx, "/sports/"+url.PathEscape(sportSlug)+"/"+url.PathEscape(categorySlug)+"/tournaments")
			if err != nil {
				listErrs.Add("stake tournaments sport=%s category=%s: %v", sportSlug, categorySlug, err)
				continue
			}
			for _, tournament := range stakeList(tPayload, "tournaments") {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				tournamentSlug := textAny(tournament["slug"])
				fPayload, err := c.stakeGet(ctx, "/sports/"+url.PathEscape(sportSlug)+"/"+url.PathEscape(categorySlug)+"/"+url.PathEscape(tournamentSlug)+"/fixtures")
				if err != nil {
					listErrs.Add("stake fixtures sport=%s category=%s tournament=%s: %v", sportSlug, categorySlug, tournamentSlug, err)
					continue
				}
				for _, fixture := range stakeList(fPayload, "fixtures") {
					if skipStakeFixture(fixture) {
						continue
					}
					slug := textAny(fixture["slug"])
					candidates = append(candidates, stakeFixtureCandidate{sport: sport, category: category, tournament: tournament, fixture: fixture, slug: slug})
				}
			}
		}
	}
	if err := listErrs.Err("stake list collection failed"); err != nil {
		return nil, err
	}
	return c.collectStakeFixtureDetails(ctx, candidates, assets)
}

type stakeFixtureCandidate struct {
	sport      map[string]any
	category   map[string]any
	tournament map[string]any
	fixture    map[string]any
	slug       string
}

func (c *HTTPCollector) collectStakeFixtureDetails(ctx context.Context, candidates []stakeFixtureCandidate, assets *AssetIndex) ([]RawMatch, error) {
	var (
		out  []RawMatch
		mu   sync.Mutex
		wg   sync.WaitGroup
		sem  = make(chan struct{}, 8)
		errs collectErrors
	)
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		candidate := candidate
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			if candidate.slug == "" {
				errs.Add("stake fixture missing slug sport=%s tournament=%s", textAny(candidate.sport["slug"]), textAny(candidate.tournament["slug"]))
				return
			}
			detail, err := c.stakeGet(ctx, "/fixtures/"+url.PathEscape(candidate.slug))
			if err != nil {
				errs.Add("stake fixture detail slug=%s: %v", candidate.slug, err)
				return
			}
			merged := mergeContext(detail, candidate.sport, candidate.category, candidate.tournament)
			if detailFixture := asMap(merged["fixture"]); len(detailFixture) > 0 && textAny(detailFixture["slug"]) == "" {
				detailFixture["slug"] = candidate.slug
			}
			c.enrichStakeFixtureWithGraphQL(ctx, merged)
			match, ok := c.parseStakeFixture(merged, assets)
			if !ok {
				errs.Add("stake fixture parse failed slug=%s", candidate.slug)
				return
			}
			if isRawMatchPrematch(match, time.Now(), scanStartBuffer) {
				mu.Lock()
				out = append(out, match)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := errs.Err("stake detail collection failed"); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].StartTime.Equal(out[j].StartTime) {
			return out[i].StartTime.Before(out[j].StartTime)
		}
		return out[i].ProviderMatchID < out[j].ProviderMatchID
	})
	return out, nil
}

func stakeSportCollectible(sport map[string]any, allowedStakeSports map[string]bool) bool {
	if strings.ToLower(textAny(sport["type"])) != "esport" || isStakeBallSport(sport) {
		return false
	}
	if _, ok := sport["enabled"]; ok && !boolish(sport["enabled"], true) {
		return false
	}
	sportSlug := textAny(sport["slug"])
	return len(allowedStakeSports) == 0 || allowedStakeSports[sportSlug]
}

func (c *HTTPCollector) parseStakeFixture(payload map[string]any, assets *AssetIndex) (RawMatch, bool) {
	fixture := detailFixture(payload)
	if fixture == nil {
		return RawMatch{}, false
	}
	sport := asMap(payload["sport"])
	category := firstMap(asMap(payload["category"]), asMap(fixture["category"]))
	tournament := firstMap(asMap(payload["tournament"]), asMap(fixture["tournament"]))
	gameType := NormalizeGameType(firstNonEmpty(textAny(sport["name"]), textAny(sport["slug"]), textAny(fixture["sport_name"])))
	competitors := stringList(fixture["competitors"])
	if len(competitors) == 0 {
		competitors = splitCompetitors(textAny(fixture["name"]))
	}
	raw := RawMatch{
		Provider:               "stake",
		ProviderMatchID:        firstNonEmpty(textAny(fixture["id"]), textAny(fixture["stake_fixture_id"]), textAny(fixture["slug"])),
		ProviderMatchSlug:      textAny(fixture["slug"]),
		ProviderSportSlug:      textAny(sport["slug"]),
		ProviderCategorySlug:   textAny(category["slug"]),
		ProviderTournamentSlug: textAny(tournament["slug"]),
		GameType:               gameType,
		LeagueID:               textAny(tournament["id"]),
		LeagueName:             textAny(tournament["name"]),
		LeagueAlias:            textAny(tournament["slug"]),
		MatchName:              textAny(fixture["name"]),
		StartTime:              parseAnyTime(firstNonEmptyAny(fixture["startTime"], fixture["start_time"])),
		Status:                 "prematch",
		RawStatus:              textAny(fixture["status"]),
		StakeProvider:          textAny(fixture["stake_provider"]),
	}
	raw.ProviderURL = stakeProviderURL(raw.ProviderSportSlug, raw.ProviderCategorySlug, raw.ProviderTournamentSlug, raw.ProviderMatchSlug)
	for i, name := range competitors {
		if i >= 2 {
			break
		}
		t := RawTeam{Provider: "stake", GameType: gameType, ProviderTeamKey: StakeTeamKey(name), Name: name, Position: i + 1}
		if mapping, ok := assets.TeamMapping("stake", gameType, t.ProviderTeamKey); ok {
			t.StandardTeamID = mapping.StandardTeamID
			t.StandardName = mapping.StandardTeamName
		}
		raw.Teams = append(raw.Teams, t)
	}
	for _, group := range stakeGroups(payload, fixture) {
		groupName := firstNonEmpty(textAny(group["raw_name"]), textAny(group["name"]))
		for _, market := range stakeMarkets(group, fixture) {
			specifiers := textAny(market["specifiers"])
			rawMarketName := firstNonEmpty(textAny(market["raw_name"]), textAny(market["name"]))
			scope := ExtractStakeScope(specifiers, rawMarketName)
			keys := strings.Join(SpecifierKeys(specifiers), ",")
			marketStatus := firstNonEmpty(textAny(market["status"]), textAny(market["raw_lifecycle_status"]))
			for _, outcome := range stakeOutcomes(market) {
				optionClass := ClassifyOption(firstNonEmpty(textAny(outcome["raw_name"]), textAny(outcome["name"])), "", "")
				rawOption, teamMeta := BuildStakeOptionSignature(textAny(outcome["raw_name"]), textAny(outcome["name"]), optionClass, competitors)
				marketUUID := firstNonEmpty(textAny(market["id"]), textAny(market["market_uuid"]))
				outcomeUUID := firstNonEmpty(textAny(outcome["id"]), textAny(outcome["outcome_uuid"]))
				marketExtID := firstNonEmpty(textAny(market["extId"]), textAny(market["ext_id"]), textAny(market["market_ext_id"]))
				outcomeExtID := firstNonEmpty(textAny(outcome["extId"]), textAny(outcome["ext_id"]), textAny(outcome["outcome_ext_id"]))
				outcomeName := firstNonEmpty(textAny(outcome["name"]), textAny(outcome["raw_name"]))
				marketItem := RawMarket{
					Provider:               "stake",
					ProviderMatchID:        raw.ProviderMatchID,
					ProviderMatchSlug:      raw.ProviderMatchSlug,
					ProviderSportSlug:      raw.ProviderSportSlug,
					ProviderCategorySlug:   raw.ProviderCategorySlug,
					ProviderTournamentSlug: raw.ProviderTournamentSlug,
					ProviderURL:            raw.ProviderURL,
					StakeProvider:          raw.StakeProvider,
					GameType:               gameType,
					RuntimeRef:             stakeRuntimeRef(marketUUID, outcomeUUID, rawMarketName, specifiers, outcomeName),
					DisplayMarket:          firstNonEmpty(textAny(market["name"]), textAny(market["raw_name"])) + " / " + outcomeName,
					RawScopeSignature:      scope,
					RawMarketSignature:     strings.Join([]string{gameType, rawMarketName, keys}, "|"),
					RawOptionSignature:     rawOption,
					Odds:                   asFloat(outcome["odds"]),
					Available:              boolish(outcome["active"], true) && stakeMarketStatusAvailable(marketStatus) && isValidDecimalOdds(asFloat(outcome["odds"])),
					Status:                 firstNonEmpty(textAny(outcome["active"]), marketStatus),
					MarketUUID:             marketUUID,
					OutcomeUUID:            outcomeUUID,
					MarketExtID:            marketExtID,
					OutcomeExtID:           outcomeExtID,
					TemplateUUID:           textAny(market["template_uuid"]),
					TemplateExtID:          firstNonEmpty(textAny(market["templateExtId"]), textAny(market["template_ext_id"])),
					TemplateName:           textAny(market["template_name"]),
					Specifiers:             specifiers,
					LastUpdate:             firstNonEmpty(textAny(market["updatedAt"]), textAny(market["updated_at"]), textAny(outcome["updatedAt"]), textAny(outcome["updated_at"])),
					UpdatedAt:              time.Now(),
				}
				if teamMeta != nil {
					marketItem.OptionProviderTeamKey = teamMeta.ProviderTeamKey
					marketItem.OptionProviderTeamName = teamMeta.Name
					if mapping, ok := assets.TeamMapping("stake", gameType, teamMeta.ProviderTeamKey); ok {
						marketItem.OptionStandardTeamID = mapping.StandardTeamID
						marketItem.OptionStandardTeamName = mapping.StandardTeamName
					}
				}
				marketItem.ScopeInstanceKey = NormalizedScopeKey(marketItem.RawScopeSignature)
				marketItem.SelectionKey = SelectionKey(marketItem)
				raw.Markets = append(raw.Markets, marketItem)
			}
		}
		_ = groupName
	}
	return raw, true
}

func NormalizeRawMatch(match *RawMatch, assets *AssetIndex) {
	match.Provider = strings.ToLower(match.Provider)
	match.GameType = NormalizeGameType(match.GameType)
	for i := range match.Teams {
		t := &match.Teams[i]
		t.Provider = match.Provider
		t.GameType = match.GameType
		if t.ProviderTeamKey == "" {
			if match.Provider == "stake" {
				t.ProviderTeamKey = StakeTeamKey(t.Name)
			} else {
				t.ProviderTeamKey = RaybetTeamKey(t.ProviderTeamID)
			}
		}
		if assets != nil {
			if mapping, ok := assets.TeamMapping(match.Provider, match.GameType, t.ProviderTeamKey); ok {
				t.StandardTeamID = mapping.StandardTeamID
				t.StandardName = mapping.StandardTeamName
			}
		}
	}
	for i := range match.Markets {
		m := &match.Markets[i]
		m.Provider = match.Provider
		m.ProviderMatchID = match.ProviderMatchID
		if m.ProviderMatchSlug == "" {
			m.ProviderMatchSlug = match.ProviderMatchSlug
		}
		m.GameType = match.GameType
		m.ScopeInstanceKey = firstNonEmpty(m.ScopeInstanceKey, NormalizedScopeKey(m.RawScopeSignature))
		m.SelectionKey = firstNonEmpty(m.SelectionKey, SelectionKey(*m))
		m.UpdatedAt = time.Now()
	}
}

func (c *HTTPCollector) raybetGet(ctx context.Context, path string, params map[string]string) (map[string]any, error) {
	var last error
	for _, base := range c.cfg.RaybetAPIBases {
		u := strings.TrimRight(base, "/") + "/" + strings.TrimLeft(path, "/")
		u = strings.Replace(u, "/v2/v2/", "/v2/", 1)
		if len(params) > 0 {
			q := url.Values{}
			for k, v := range params {
				q.Set(k, v)
			}
			u += "?" + q.Encode()
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		req.Header.Set("accept", "application/json, text/plain, */*")
		req.Header.Set("origin", c.cfg.RaybetOrigin)
		req.Header.Set("referer", strings.TrimRight(c.cfg.RaybetOrigin, "/")+"/")
		req.Header.Set("user-agent", "Mozilla/5.0")
		payload, err := c.doJSON(req)
		if err == nil {
			return payload, nil
		}
		last = err
	}
	return nil, last
}

func (c *HTTPCollector) stakeGet(ctx context.Context, path string) (map[string]any, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.StakeOddsDataBase+"/"+strings.TrimLeft(path, "/"), nil)
	req.Header.Set("accept", "application/json")
	if c.cfg.StakeAPIKey != "" {
		req.Header.Set("X-API-KEY", c.cfg.StakeAPIKey)
	}
	return c.doJSON(req)
}

const stakeSlugFixtureGraphQLQuery = `query ScanSlugFixture($fixture: String!) {
  slugFixture(fixture: $fixture) {
    id
    provider
    status
    slug
    groups(status: [active, suspended]) {
      id
      name
      marketCount
      templates(limit: 100) {
        id
        name
        extId
        rank
        markets {
          id
          extId
          templateExtId
          name
          status
          specifiers
          extendedSpecifiers
          outcomes {
            id
            extId
            name
            odds
            active
            voidFactor
          }
        }
      }
    }
  }
}`

func (c *HTTPCollector) enrichStakeFixtureWithGraphQL(ctx context.Context, payload map[string]any) {
	if !c.cfg.StakeGraphQLEnabled || strings.TrimSpace(c.cfg.StakeGraphQLURL) == "" {
		return
	}
	fixture := detailFixture(payload)
	if fixture == nil {
		return
	}
	slug := textAny(fixture["slug"])
	if slug == "" {
		return
	}
	referer := stakeGraphQLReferer(payload, fixture)
	var graphPayload map[string]any
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		graphPayload, err = c.stakeGraphQLSlugFixture(ctx, slug, referer)
		if err == nil && len(stakeGraphQLFixture(graphPayload)) > 0 {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(250*(attempt+1)) * time.Millisecond):
		}
	}
	if err != nil {
		return
	}
	_ = enrichStakePayloadWithGraphQL(payload, graphPayload)
}

func stakeGraphQLReferer(payload, fixture map[string]any) string {
	sport := asMap(payload["sport"])
	category := firstMap(asMap(payload["category"]), asMap(fixture["category"]))
	tournament := firstMap(asMap(payload["tournament"]), asMap(fixture["tournament"]))
	if referer := stakeProviderURL(textAny(sport["slug"]), textAny(category["slug"]), textAny(tournament["slug"]), textAny(fixture["slug"])); referer != "" {
		return referer
	}
	return "https://stake.com/zh/sports/" + url.PathEscape(textAny(fixture["slug"]))
}

func (c *HTTPCollector) stakeGraphQLSlugFixture(ctx context.Context, slug, referer string) (map[string]any, error) {
	body, _ := json.Marshal(map[string]any{
		"query":     stakeSlugFixtureGraphQLQuery,
		"variables": map[string]any{"fixture": slug},
	})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.StakeGraphQLURL, bytes.NewReader(body))
	req.Header.Set("accept", "application/json")
	req.Header.Set("content-type", "application/json")
	req.Header.Set("origin", "https://stake.com")
	req.Header.Set("referer", referer)
	req.Header.Set("user-agent", "Mozilla/5.0")
	payload, err := c.doJSON(req)
	if err != nil {
		return nil, err
	}
	if errors := mapList(payload["errors"]); len(errors) > 0 {
		return nil, fmt.Errorf("stake graphql: %s", textAny(errors[0]["message"]))
	}
	return payload, nil
}

type stakeGraphQLMarketRef struct {
	GroupID             string
	GroupName           string
	TemplateID          string
	TemplateName        string
	TemplateExtID       string
	MarketID            string
	MarketExtID         string
	MarketTemplateExtID string
	Name                string
	Specifiers          string
	ExtendedSpecifiers  string
	Outcomes            []stakeGraphQLOutcomeRef
}

type stakeGraphQLOutcomeRef struct {
	ID         string
	ExtID      string
	Name       string
	Odds       float64
	Active     string
	VoidFactor string
}

func enrichStakePayloadWithGraphQL(payload, graphPayload map[string]any) bool {
	fixture := detailFixture(payload)
	graphFixture := stakeGraphQLFixture(graphPayload)
	if fixture == nil || len(graphFixture) == 0 {
		return false
	}
	if textAny(fixture["id"]) == "" {
		fixture["id"] = textAny(graphFixture["id"])
	}
	if provider := textAny(graphFixture["provider"]); provider != "" {
		fixture["stake_provider"] = provider
	}
	refs := stakeGraphQLMarketRefs(graphFixture)
	if len(refs) == 0 {
		return false
	}
	changed := false
	for _, group := range stakeGroups(payload, fixture) {
		for _, market := range stakeMarkets(group, fixture) {
			rawMarketName := firstNonEmpty(textAny(market["raw_name"]), textAny(market["name"]))
			specifiers := textAny(market["specifiers"])
			for _, outcome := range stakeOutcomes(market) {
				outcomeName := firstNonEmpty(textAny(outcome["raw_name"]), textAny(outcome["name"]))
				ref, outcomeRef, ok := findStakeGraphQLOutcome(refs, rawMarketName, specifiers, outcomeName)
				if !ok {
					continue
				}
				market["market_uuid"] = ref.MarketID
				market["market_ext_id"] = ref.MarketExtID
				market["template_uuid"] = ref.TemplateID
				market["template_name"] = ref.TemplateName
				market["template_ext_id"] = firstNonEmpty(ref.MarketTemplateExtID, ref.TemplateExtID)
				outcome["outcome_uuid"] = outcomeRef.ID
				outcome["outcome_ext_id"] = outcomeRef.ExtID
				changed = true
			}
		}
	}
	return changed
}

func stakeGraphQLFixture(payload map[string]any) map[string]any {
	data := asMap(payload["data"])
	if fixture := asMap(data["slugFixture"]); len(fixture) > 0 {
		return fixture
	}
	return asMap(payload["slugFixture"])
}

func stakeGraphQLMarketRefs(fixture map[string]any) []stakeGraphQLMarketRef {
	var refs []stakeGraphQLMarketRef
	for _, group := range mapList(fixture["groups"]) {
		groupID := textAny(group["id"])
		groupName := textAny(group["name"])
		for _, template := range mapList(group["templates"]) {
			templateID := textAny(template["id"])
			templateName := textAny(template["name"])
			templateExtID := textAny(template["extId"])
			for _, market := range flattenMapList(template["markets"]) {
				ref := stakeGraphQLMarketRef{
					GroupID:             groupID,
					GroupName:           groupName,
					TemplateID:          templateID,
					TemplateName:        templateName,
					TemplateExtID:       templateExtID,
					MarketID:            textAny(market["id"]),
					MarketExtID:         textAny(market["extId"]),
					MarketTemplateExtID: textAny(market["templateExtId"]),
					Name:                textAny(market["name"]),
					Specifiers:          textAny(market["specifiers"]),
					ExtendedSpecifiers:  textAny(market["extendedSpecifiers"]),
				}
				for _, outcome := range mapList(market["outcomes"]) {
					ref.Outcomes = append(ref.Outcomes, stakeGraphQLOutcomeRef{
						ID:         textAny(outcome["id"]),
						ExtID:      textAny(outcome["extId"]),
						Name:       textAny(outcome["name"]),
						Odds:       asFloat(outcome["odds"]),
						Active:     textAny(outcome["active"]),
						VoidFactor: textAny(outcome["voidFactor"]),
					})
				}
				if ref.MarketID != "" && len(ref.Outcomes) > 0 {
					refs = append(refs, ref)
				}
			}
		}
	}
	return refs
}

func findStakeGraphQLOutcome(refs []stakeGraphQLMarketRef, marketName, specifiers, outcomeName string) (stakeGraphQLMarketRef, stakeGraphQLOutcomeRef, bool) {
	var bestRef stakeGraphQLMarketRef
	var bestOutcome stakeGraphQLOutcomeRef
	bestScore := -1
	for _, ref := range refs {
		if !stakeMarketNamesCompatible(marketName, ref.Name) {
			continue
		}
		specOK := stakeSpecifiersCompatible(specifiers, ref.Specifiers)
		if !specOK && ref.ExtendedSpecifiers != "" {
			specOK = stakeSpecifiersCompatible(specifiers, ref.ExtendedSpecifiers)
		}
		if !specOK {
			continue
		}
		for _, outcome := range ref.Outcomes {
			if !stakeOutcomeNamesCompatible(outcomeName, outcome.Name) {
				continue
			}
			score := 0
			if NormalizeName(marketName) == NormalizeName(ref.Name) {
				score += 40
			}
			if normalizedStakeSpecifiers(specifiers) != "" && normalizedStakeSpecifiers(specifiers) == normalizedStakeSpecifiers(ref.Specifiers) {
				score += 30
			}
			if NormalizeName(outcomeName) == NormalizeName(outcome.Name) {
				score += 40
			} else {
				score += 20
			}
			if outcome.ID != "" {
				score += 10
			}
			if score > bestScore {
				bestScore = score
				bestRef = ref
				bestOutcome = outcome
			}
		}
	}
	return bestRef, bestOutcome, bestScore >= 50 && bestOutcome.ID != ""
}

func stakeMarketNamesCompatible(left, right string) bool {
	leftNorm := NormalizeName(left)
	rightNorm := NormalizeName(right)
	return leftNorm != "" && leftNorm == rightNorm
}

func stakeSpecifiersCompatible(left, right string) bool {
	leftNorm := normalizedStakeSpecifiers(left)
	rightNorm := normalizedStakeSpecifiers(right)
	if leftNorm == "" || rightNorm == "" {
		return true
	}
	return leftNorm == rightNorm
}

func normalizedStakeSpecifiers(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	parts := strings.FieldsFunc(value, func(r rune) bool {
		return r == '|' || r == ';' || r == '&'
	})
	var normalized []string
	for _, part := range parts {
		if p := strings.ToLower(strings.TrimSpace(part)); p != "" {
			normalized = append(normalized, p)
		}
	}
	sort.Strings(normalized)
	return strings.Join(normalized, "|")
}

func stakeOutcomeNamesCompatible(left, right string) bool {
	leftNorm := NormalizeName(left)
	rightNorm := NormalizeName(right)
	if leftNorm != "" && leftNorm == rightNorm {
		return true
	}
	leftBase := stakeOutcomeWithoutLine(left)
	rightBase := stakeOutcomeWithoutLine(right)
	if leftBase != "" && leftBase == rightBase {
		return true
	}
	return leftBase != "" && rightBase != "" && (strings.Contains(leftBase, rightBase) || strings.Contains(rightBase, leftBase))
}

func stakeOutcomeWithoutLine(value string) string {
	value = strings.NewReplacer("(", " ", ")", " ", "+", " ", "-", " ").Replace(strings.ToLower(value))
	fields := strings.Fields(value)
	kept := fields[:0]
	for _, field := range fields {
		if _, err := strconv.ParseFloat(strings.TrimSpace(field), 64); err == nil {
			continue
		}
		kept = append(kept, field)
	}
	return NormalizeName(strings.Join(kept, " "))
}

func (c *HTTPCollector) doJSON(req *http.Request) (map[string]any, error) {
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("%s: %s", resp.Status, string(body[:min(len(body), 300)]))
	}
	var decoded any
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, err
	}
	if payload := asMap(decoded); len(payload) > 0 {
		return payload, nil
	}
	if list := mapList(decoded); len(list) > 0 {
		items := make([]any, 0, len(list))
		for _, item := range list {
			items = append(items, item)
		}
		return map[string]any{"items": items}, nil
	}
	return map[string]any{}, nil
}

func resultList(payload any) []map[string]any {
	m := asMap(payload)
	if len(m) == 0 {
		return mapList(payload)
	}
	for _, key := range []string{"result", "data", "list", "items", "matches"} {
		if list := mapList(m[key]); len(list) > 0 {
			return list
		}
	}
	return nil
}

func raybetDetailMatch(payload map[string]any) map[string]any {
	for _, key := range []string{"result", "data"} {
		v := payload[key]
		if m := asMap(v); len(m) > 0 {
			if inner := asMap(m["match"]); len(inner) > 0 {
				return inner
			}
			if _, ok := m["odds"]; ok {
				return m
			}
		}
	}
	return payload
}

func stakeList(payload map[string]any, key string) []map[string]any {
	if list := mapList(payload[key]); len(list) > 0 {
		return list
	}
	if data := asMap(payload["data"]); len(data) > 0 {
		if list := mapList(data[key]); len(list) > 0 {
			return list
		}
	}
	return resultList(payload)
}

func detailFixture(payload map[string]any) map[string]any {
	for _, key := range []string{"fixture", "sportFixture", "data", "result"} {
		if m := asMap(payload[key]); len(m) > 0 {
			if inner := detailFixture(m); inner != nil {
				return inner
			}
			return m
		}
	}
	if payload["markets"] != nil || payload["groups"] != nil {
		return payload
	}
	return nil
}

func stakeGroups(payload, fixture map[string]any) []map[string]any {
	if groups := mapList(payload["groups"]); len(groups) > 0 {
		return groups
	}
	if groups := mapList(fixture["groups"]); len(groups) > 0 {
		return groups
	}
	return []map[string]any{{"markets": fixture["markets"], "name": "main", "raw_name": "main"}}
}

func stakeMarkets(group, fixture map[string]any) []map[string]any {
	if markets := flattenMapList(group["markets"]); len(markets) > 0 {
		return markets
	}
	return flattenMapList(fixture["markets"])
}

func stakeOutcomes(market map[string]any) []map[string]any {
	return mapList(market["outcomes"])
}

func mergeContext(detail, sport, category, tournament map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range detail {
		out[k] = v
	}
	out["sport"] = sport
	out["category"] = category
	out["tournament"] = tournament
	return out
}

func stakeProviderURL(sportSlug, categorySlug, tournamentSlug, fixtureSlug string) string {
	if fixtureSlug == "" {
		return ""
	}
	parts := []string{"zh", "sports"}
	for _, part := range []string{sportSlug, categorySlug, tournamentSlug, fixtureSlug} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	encoded := make([]string, 0, len(parts))
	for _, part := range parts {
		encoded = append(encoded, url.PathEscape(part))
	}
	return "https://stake.com/" + strings.Join(encoded, "/")
}

func skipStakeFixture(fixture map[string]any) bool {
	start := parseAnyTime(firstNonEmptyAny(fixture["startTime"], fixture["start_time"]))
	if !start.IsZero() && !start.After(time.Now().Add(scanStartBuffer)) {
		return true
	}
	status := strings.ToLower(textAny(fixture["status"]))
	if status != "" && !contains([]string{"active", "prematch", "pre-match", "pre_match", "upcoming", "not_started", "not-started", "not started"}, status) {
		return true
	}
	if !boolish(firstNonEmptyAny(fixture["preMatchEnabled"], fixture["pre_match_enabled"], true), true) {
		return true
	}
	return false
}

func isRaybetEsport(game map[string]any) bool {
	id := asInt(game["id"])
	if containsInt([]int{
		70,       // LOL
		71,       // StarCraft2
		74,       // KOG
		82,       // Overwatch
		140,      // CS2
		151,      // DOTA2
		19334,    // PUBG
		19972,    // Warcraft 3
		153016,   // COD
		1072049,  // Rainbow 6
		10353180, // CF
		37197927, // VALORANT
		37360538, // Wild Rift
		37425818, // AOV
		37480401, // Mobile Legends
		37487918, // NARAKA
		37924754, // Apex Legends
		37934327, // Age of Empires
		37934328, // Brawl Stars
	}, id) {
		return true
	}
	for _, value := range []string{textAny(game["short_name"]), textAny(game["name"]), textAny(game["slug"])} {
		if value != "" && NormalizeGameType(value) != value {
			return true
		}
	}
	text := strings.ToLower(textAny(game["name"]) + " " + textAny(game["short_name"]) + " " + textAny(game["slug"]))
	return containsAny(text, []string{
		"lol", "league of legends", "wild rift", "激斗峡谷", "英雄联盟",
		"cs", "counter-strike", "counter strike",
		"dota", "valorant", "无畏契约",
		"mobile legends", "无尽对决",
		"crossfire", "cross fire", "穿越火线",
		"rainbow 6", "rainbow six", "rainbow-six", "彩虹六号",
		"call of duty", "call-of-duty", "cod", "使命召唤",
		"starcraft", "星际争霸",
		"overwatch", "守望先锋",
		"warcraft", "魔兽争霸",
		"kog", "king of glory", "kings of glory", "王者荣耀",
		"pubg", "绝地求生",
		"naraka", "永劫无间",
		"apex", "apex legends",
		"brawl stars", "荒野乱斗",
		"age of empires", "帝国时代",
		"aov", "传说对决",
	})
}

func isBallGame(game map[string]any) bool {
	text := strings.ToLower(textAny(game["name"]) + " " + textAny(game["short_name"]) + " " + textAny(game["slug"]))
	return containsAny(text, []string{"basketball", "soccer", "football", "tennis", "baseball", "hockey", "cricket", "fifa", "nba", "efootball", "足球", "篮球"})
}

func isStakeBallSport(sport map[string]any) bool { return isBallGame(sport) }

func stringSet(values []string) map[string]bool {
	out := map[string]bool{}
	for _, value := range values {
		if v := strings.TrimSpace(value); v != "" {
			out[v] = true
		}
	}
	return out
}

func stakeRuntimeRef(marketUUID, outcomeUUID, marketName, specifiers, outcomeName string) string {
	parts := []string{
		firstNonEmpty(marketUUID, NormalizeName(marketName)),
		firstNonEmpty(outcomeUUID, NormalizeName(outcomeName)),
	}
	if strings.TrimSpace(specifiers) != "" {
		parts = append(parts, specifiers)
	}
	return strings.Join(parts, "::")
}

func mapList(v any) []map[string]any {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []map[string]any
	for _, item := range arr {
		if m := asMap(item); len(m) > 0 {
			out = append(out, m)
		}
	}
	return out
}

func flattenMapList(v any) []map[string]any {
	var out []map[string]any
	switch t := v.(type) {
	case []any:
		for _, item := range t {
			if m := asMap(item); len(m) > 0 {
				out = append(out, m)
				continue
			}
			out = append(out, flattenMapList(item)...)
		}
	case map[string]any:
		out = append(out, t)
	}
	return out
}

func stakeMarketStatusAvailable(status string) bool {
	status = strings.ToLower(strings.TrimSpace(status))
	if status == "" {
		return true
	}
	return !contains([]string{"closed", "close", "suspended", "disabled", "inactive", "cancelled", "canceled", "settled", "stale"}, status)
}

func stringList(v any) []string {
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		var out []string
		for _, item := range t {
			if s := textAny(item); s != "" {
				out = append(out, s)
			} else if m := asMap(item); len(m) > 0 {
				out = append(out, firstNonEmpty(textAny(m["name"]), textAny(m["competitorName"])))
			}
		}
		return out
	case string:
		var arr []string
		if json.Unmarshal([]byte(t), &arr) == nil {
			return arr
		}
		var anyArr []any
		if json.Unmarshal([]byte(t), &anyArr) == nil {
			return stringList(anyArr)
		}
		return splitCompetitors(t)
	default:
		return nil
	}
}

func splitCompetitors(name string) []string {
	if strings.Contains(name, " - ") {
		parts := strings.SplitN(name, " - ", 2)
		return []string{strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])}
	}
	return nil
}

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func firstMap(values ...map[string]any) map[string]any {
	for _, item := range values {
		if len(item) > 0 {
			return item
		}
	}
	return map[string]any{}
}

func textAny(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	case json.Number:
		return t.String()
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

func asInt(v any) int {
	i, _ := strconv.Atoi(textAny(v))
	return i
}

func asFloat(v any) float64 {
	f, _ := strconv.ParseFloat(textAny(v), 64)
	return f
}

func boolish(v any, fallback bool) bool {
	switch t := v.(type) {
	case bool:
		return t
	case float64:
		return t != 0
	case int:
		return t != 0
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "1", "true", "yes", "active":
			return true
		case "0", "false", "no", "inactive", "disabled":
			return false
		}
	}
	return fallback
}

func parseAnyTime(v any) time.Time {
	return parseAnyTimeInLocation(v, time.UTC)
}

func parseAnyTimeInLocation(v any, loc *time.Location) time.Time {
	text := textAny(v)
	if text == "" {
		return time.Time{}
	}
	if loc == nil {
		loc = time.UTC
	}
	if ms, err := strconv.ParseInt(text, 10, 64); err == nil && ms > 1000000000 {
		if ms > 100000000000 {
			return time.UnixMilli(ms)
		}
		return time.Unix(ms, 0)
	}
	if parsed, err := time.Parse(time.RFC3339, text); err == nil {
		return parsed
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04"} {
		if parsed, err := time.Parse(layout, text[:min(len(text), len(layout))]); err == nil {
			return time.Date(parsed.Year(), parsed.Month(), parsed.Day(), parsed.Hour(), parsed.Minute(), parsed.Second(), parsed.Nanosecond(), loc)
		}
	}
	return time.Time{}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func firstNonEmptyAny(values ...any) any {
	for _, value := range values {
		if textAny(value) != "" {
			return value
		}
	}
	return nil
}

func contains(values []string, needle string) bool {
	for _, value := range values {
		if value == needle {
			return true
		}
	}
	return false
}

func containsAny(text string, tokens []string) bool {
	for _, token := range tokens {
		if strings.Contains(text, token) {
			return true
		}
	}
	return false
}

func containsInt(values []int, needle int) bool {
	for _, value := range values {
		if value == needle {
			return true
		}
	}
	return false
}

func maxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

func minDuration(a, b time.Duration) time.Duration {
	if a <= 0 {
		return b
	}
	if b <= 0 || a < b {
		return a
	}
	return b
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
