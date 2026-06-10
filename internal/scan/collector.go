package scan

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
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

func NewCollector(cfg Config) Collector {
	return &HTTPCollector{cfg: cfg, httpClient: &http.Client{Timeout: maxDuration(cfg.RaybetRequestTimeout, cfg.StakeRequestTimeout)}}
}

func (c *HTTPCollector) Collect(ctx context.Context, assets *AssetIndex) ([]RawMatch, error) {
	if c.cfg.FixtureRaybetJSON != "" || c.cfg.FixtureStakeJSON != "" {
		return c.collectFixtures(assets)
	}
	raybet, rbErr := c.collectRaybet(ctx, assets)
	stake, stErr := c.collectStake(ctx, assets)
	if rbErr != nil && stErr != nil {
		return nil, fmt.Errorf("raybet: %v; stake: %v", rbErr, stErr)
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
			if match.Provider == "stake" && want[match.ProviderMatchID] {
				out = append(out, match)
			}
		}
		return out, nil
	}
	var out []RawMatch
	for _, fixtureID := range fixtureIDs {
		detail, err := c.stakeGet(ctx, "/fixtures/"+url.PathEscape(fixtureID))
		if err != nil {
			continue
		}
		if match, ok := c.parseStakeFixture(detail, assets); ok {
			out = append(out, match)
		}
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
				break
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
	var out []RawMatch
	for _, item := range seen {
		matchID := textAny(item["id"])
		gameID := textAny(item["game_id"])
		detail, err := c.raybetGet(ctx, "/v2/odds", map[string]string{"match_id": matchID, "game_id": gameID})
		if err != nil {
			continue
		}
		match := raybetDetailMatch(detail)
		if match == nil {
			match = item
		}
		if odds := resultList(match["odds"]); len(odds) == 0 {
			continue
		}
		raw := c.parseRaybetMatch(match, gameByID[gameID], assets)
		if len(raw.Markets) > 0 {
			out = append(out, raw)
		}
	}
	return out, nil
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
		StartTime:       parseAnyTime(match["start_time"]),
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
			Available:          asInt(odd["status"]) == 1 && asFloat(odd["odds"]) > 1,
			Status:             textAny(odd["status"]),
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

func (c *HTTPCollector) collectStake(ctx context.Context, assets *AssetIndex) ([]RawMatch, error) {
	sportsPayload, err := c.stakeGet(ctx, "/sports")
	if err != nil {
		return nil, err
	}
	var out []RawMatch
	for _, sport := range stakeList(sportsPayload, "sports") {
		if strings.ToLower(textAny(sport["type"])) != "esport" || isStakeBallSport(sport) {
			continue
		}
		sportSlug := textAny(sport["slug"])
		catPayload, err := c.stakeGet(ctx, "/sports/"+url.PathEscape(sportSlug)+"/categories")
		if err != nil {
			continue
		}
		for _, category := range stakeList(catPayload, "categories") {
			categorySlug := textAny(category["slug"])
			tPayload, err := c.stakeGet(ctx, "/sports/"+url.PathEscape(sportSlug)+"/"+url.PathEscape(categorySlug)+"/tournaments")
			if err != nil {
				continue
			}
			for _, tournament := range stakeList(tPayload, "tournaments") {
				tournamentSlug := textAny(tournament["slug"])
				fPayload, err := c.stakeGet(ctx, "/sports/"+url.PathEscape(sportSlug)+"/"+url.PathEscape(categorySlug)+"/"+url.PathEscape(tournamentSlug)+"/fixtures")
				if err != nil {
					continue
				}
				for _, fixture := range stakeList(fPayload, "fixtures") {
					if skipStakeFixture(fixture) {
						continue
					}
					slug := textAny(fixture["slug"])
					detail, err := c.stakeGet(ctx, "/fixtures/"+url.PathEscape(slug))
					if err != nil {
						continue
					}
					if match, ok := c.parseStakeFixture(mergeContext(detail, sport, category, tournament), assets); ok {
						out = append(out, match)
					}
				}
			}
		}
	}
	return out, nil
}

func (c *HTTPCollector) parseStakeFixture(payload map[string]any, assets *AssetIndex) (RawMatch, bool) {
	fixture := detailFixture(payload)
	if fixture == nil {
		return RawMatch{}, false
	}
	sport := asMap(payload["sport"])
	tournament := firstMap(asMap(payload["tournament"]), asMap(fixture["tournament"]))
	gameType := NormalizeGameType(firstNonEmpty(textAny(sport["name"]), textAny(sport["slug"]), textAny(fixture["sport_name"])))
	competitors := stringList(fixture["competitors"])
	if len(competitors) == 0 {
		competitors = splitCompetitors(textAny(fixture["name"]))
	}
	raw := RawMatch{
		Provider:        "stake",
		ProviderMatchID: firstNonEmpty(textAny(fixture["id"]), textAny(fixture["stake_fixture_id"])),
		GameType:        gameType,
		LeagueID:        textAny(tournament["id"]),
		LeagueName:      textAny(tournament["name"]),
		LeagueAlias:     textAny(tournament["slug"]),
		MatchName:       textAny(fixture["name"]),
		StartTime:       parseAnyTime(firstNonEmptyAny(fixture["startTime"], fixture["start_time"])),
		Status:          "prematch",
		RawStatus:       textAny(fixture["status"]),
	}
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
	for _, group := range stakeGroups(fixture) {
		groupName := firstNonEmpty(textAny(group["raw_name"]), textAny(group["name"]))
		for _, market := range stakeMarkets(group, fixture) {
			specifiers := textAny(market["specifiers"])
			rawMarketName := firstNonEmpty(textAny(market["raw_name"]), textAny(market["name"]))
			scope := ExtractStakeScope(specifiers, rawMarketName)
			keys := strings.Join(SpecifierKeys(specifiers), ",")
			for _, outcome := range stakeOutcomes(market) {
				optionClass := ClassifyOption(firstNonEmpty(textAny(outcome["raw_name"]), textAny(outcome["name"])), "", "")
				rawOption, teamMeta := BuildStakeOptionSignature(textAny(outcome["raw_name"]), textAny(outcome["name"]), optionClass, competitors)
				marketItem := RawMarket{
					Provider:           "stake",
					ProviderMatchID:    raw.ProviderMatchID,
					GameType:           gameType,
					RuntimeRef:         firstNonEmpty(textAny(outcome["id"]), textAny(outcome["outcome_uuid"])),
					DisplayMarket:      firstNonEmpty(textAny(market["name"]), textAny(market["raw_name"])) + " / " + firstNonEmpty(textAny(outcome["name"]), textAny(outcome["raw_name"])),
					RawScopeSignature:  scope,
					RawMarketSignature: strings.Join([]string{gameType, rawMarketName, keys}, "|"),
					RawOptionSignature: rawOption,
					Odds:               asFloat(outcome["odds"]),
					Available:          boolish(outcome["active"], true) && asFloat(outcome["odds"]) > 1,
					Status:             textAny(firstNonEmptyAny(outcome["active"], market["status"])),
					MarketUUID:         firstNonEmpty(textAny(market["id"]), textAny(market["market_uuid"])),
					OutcomeUUID:        firstNonEmpty(textAny(outcome["id"]), textAny(outcome["outcome_uuid"])),
					Specifiers:         specifiers,
					UpdatedAt:          time.Now(),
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
	if len(raw.Markets) == 0 {
		return RawMatch{}, false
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
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	return payload, nil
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

func stakeGroups(fixture map[string]any) []map[string]any {
	if groups := mapList(fixture["groups"]); len(groups) > 0 {
		return groups
	}
	return []map[string]any{{"markets": fixture["markets"], "name": "main", "raw_name": "main"}}
}

func stakeMarkets(group, fixture map[string]any) []map[string]any {
	if markets := mapList(group["markets"]); len(markets) > 0 {
		return markets
	}
	return mapList(fixture["markets"])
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

func skipStakeFixture(fixture map[string]any) bool {
	start := parseAnyTime(firstNonEmptyAny(fixture["startTime"], fixture["start_time"]))
	if !start.IsZero() && !start.After(time.Now().Add(-time.Minute)) {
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
	if containsInt([]int{70, 140, 151, 10353180, 37197927, 37480401}, id) {
		return true
	}
	text := strings.ToLower(textAny(game["name"]) + " " + textAny(game["short_name"]))
	return containsAny(text, []string{"lol", "league of legends", "cs", "dota", "valorant", "mobile legends", "crossfire", "starcraft", "overwatch", "warcraft", "kog"})
}

func isBallGame(game map[string]any) bool {
	text := strings.ToLower(textAny(game["name"]) + " " + textAny(game["short_name"]) + " " + textAny(game["slug"]))
	return containsAny(text, []string{"basketball", "soccer", "football", "tennis", "baseball", "hockey", "cricket", "fifa", "nba", "efootball", "足球", "篮球"})
}

func isStakeBallSport(sport map[string]any) bool { return isBallGame(sport) }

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
	text := textAny(v)
	if text == "" {
		return time.Time{}
	}
	if ms, err := strconv.ParseInt(text, 10, 64); err == nil && ms > 1000000000 {
		if ms > 100000000000 {
			return time.UnixMilli(ms)
		}
		return time.Unix(ms, 0)
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04"} {
		if parsed, err := time.Parse(layout, text[:min(len(text), len(layout))]); err == nil {
			return parsed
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

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
