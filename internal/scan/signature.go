package scan

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	nonNameChars       = regexp.MustCompile(`[^a-z0-9\p{Han}]+`)
	gameTokenNonWordRe = regexp.MustCompile(`[^a-z0-9]+`)
	lineRe             = regexp.MustCompile(`[-+]?\d+(?:\.\d+)?`)
	mapRe              = regexp.MustCompile(`(?i)^map\s*(\d+)$|^map(\d+)$`)
	roundRe            = regexp.MustCompile(`(?i)^round\s*(\d+)$|^round(\d+)$`)
	rScopeRe           = regexp.MustCompile(`(?i)^r(\d+)$`)
)

type gameEntry struct {
	Key    string
	Values []string
}

var gameRegistry = []gameEntry{
	{"LOL", []string{"lol", "leagueoflegends", "league-of-legends"}},
	{"DOTA2", []string{"dota2", "dota-2", "dota2duels", "dota-2-duels"}},
	{"CS2", []string{"cs2", "cs2duels", "counterstrike", "counter-strike", "counterstrike2", "counter-strike-2", "counterstrike2duels", "counter-strike-2-duels"}},
	{"KOG", []string{"kog", "kingofglory", "kingsofglory", "kings-of-glory"}},
	{"RAINBOW_SIX", []string{"rainbow6", "rainbowsix", "rainbow-six"}},
	{"CF", []string{"cf", "crossfire"}},
	{"VALORANT", []string{"valorant"}},
	{"Mobile Legends", []string{"mobilelegends", "mobile-legends"}},
	{"StarCraft2", []string{"starcraft2", "starcraft-2"}},
	{"Overwatch 2", []string{"overwatch", "overwatch2"}},
	{"COD", []string{"cod", "callofduty", "call-of-duty"}},
}

var gameAlias = func() map[string]string {
	m := map[string]string{}
	for _, entry := range gameRegistry {
		m[gameToken(entry.Key)] = entry.Key
		for _, value := range entry.Values {
			m[gameToken(value)] = entry.Key
		}
	}
	return m
}()

func NormalizeGameType(value string) string {
	text := strings.TrimSpace(value)
	if text == "" {
		return ""
	}
	if key, ok := gameAlias[gameToken(text)]; ok {
		return key
	}
	return text
}

func gameToken(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.ReplaceAll(value, "two", "2")
	return gameTokenNonWordRe.ReplaceAllString(value, "")
}

func NormalizeName(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.NewReplacer(" ", "", "_", "", "-", "", ".", "").Replace(value)
	return nonNameChars.ReplaceAllString(value, "")
}

func StakeTeamKey(name string) string { return NormalizeName(name) }
func RaybetTeamKey(id string) string  { return strings.TrimSpace(id) }

func ClassifyOption(name, value, teamID string) string {
	text := strings.ToLower(strings.TrimSpace(name + " " + value))
	if strings.Contains(text, "over") || strings.Contains(text, "under") || strings.Contains(text, "大于") || strings.Contains(text, "小于") || strings.HasPrefix(text, ">") || strings.HasPrefix(text, "<") {
		return "over_under"
	}
	if text == "yes" || text == "no" || text == "是" || text == "否" {
		return "yes_no"
	}
	if strings.TrimSpace(teamID) != "" && teamID != "0" {
		return "team"
	}
	if regexp.MustCompile(`\b\d+\s*[-:]\s*\d+\b`).MatchString(text) {
		return "exact_value"
	}
	return "enum_value"
}

func overUnderRole(text string) string {
	lower := strings.ToLower(text)
	if strings.Contains(lower, "over") || strings.Contains(lower, "大于") || strings.HasPrefix(strings.TrimSpace(lower), ">") {
		return "over"
	}
	if strings.Contains(lower, "under") || strings.Contains(lower, "小于") || strings.HasPrefix(strings.TrimSpace(lower), "<") {
		return "under"
	}
	return "unknown"
}

func yesNoRole(text string) string {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "yes", "是":
		return "yes"
	case "no", "否":
		return "no"
	default:
		return "unknown"
	}
}

func BuildRaybetOptionSignature(name, value, teamID, optionClass string, teamSide map[string]string) string {
	text := name + " " + value
	switch optionClass {
	case "team":
		side := teamSide[strings.TrimSpace(teamID)]
		if side == "" {
			side = "team_unknown"
		}
		return "team|" + side
	case "over_under":
		return "over_under|" + overUnderRole(text)
	case "yes_no":
		if value == "" {
			value = name
		}
		return "yes_no|" + yesNoRole(value)
	case "exact_value":
		if value == "" {
			value = name
		}
		return "exact_value|" + NormalizeName(value)
	default:
		if value == "" {
			value = name
		}
		return "enum_value|" + NormalizeName(value)
	}
}

func BuildStakeOptionSignature(outcomeRaw, outcomeName, optionClass string, competitors []string) (string, *RawTeam) {
	text := outcomeRaw + " " + outcomeName
	if optionClass == "over_under" {
		return "over_under|" + overUnderRole(text), nil
	}
	if optionClass == "yes_no" {
		raw := outcomeRaw
		if raw == "" {
			raw = outcomeName
		}
		return "yes_no|" + yesNoRole(raw), nil
	}
	if optionClass == "exact_value" {
		raw := outcomeRaw
		if raw == "" {
			raw = outcomeName
		}
		return "exact_value|" + NormalizeName(raw), nil
	}
	if meta := stakeOutcomeTeamMeta(text, competitors); meta != nil {
		return fmt.Sprintf("team|team_%c", 'a'+meta.Position-1), meta
	}
	if optionClass == "team" {
		return "team|team_unknown", nil
	}
	raw := outcomeRaw
	if raw == "" {
		raw = outcomeName
	}
	return "enum_value|" + NormalizeName(raw), nil
}

func stakeOutcomeTeamMeta(text string, competitors []string) *RawTeam {
	normalized := NormalizeName(text)
	for i, name := range competitors {
		if i >= 2 {
			break
		}
		if team := NormalizeName(name); team != "" && strings.Contains(normalized, team) {
			return &RawTeam{Provider: "stake", ProviderTeamKey: StakeTeamKey(name), Name: name, Position: i + 1}
		}
	}
	bestScore := 0
	bestIndex := -1
	for i, name := range competitors {
		if i >= 2 {
			break
		}
		score := tokenMatchScore(text, name)
		if score > bestScore {
			bestScore = score
			bestIndex = i
		}
	}
	if bestIndex >= 0 {
		name := competitors[bestIndex]
		return &RawTeam{Provider: "stake", ProviderTeamKey: StakeTeamKey(name), Name: name, Position: bestIndex + 1}
	}
	return nil
}

func tokenMatchScore(text, team string) int {
	a := informativeTokens(text)
	b := informativeTokens(team)
	common := 0
	for token := range b {
		if a[token] {
			common++
		}
	}
	if common >= 2 {
		return 80 + common
	}
	if common == 1 && len(b) <= 3 {
		return 55
	}
	return 0
}

func informativeTokens(value string) map[string]bool {
	out := map[string]bool{}
	for _, token := range regexp.MustCompile(`[A-Za-z0-9]+`).FindAllString(strings.ToLower(value), -1) {
		if len(token) <= 1 {
			continue
		}
		switch token {
		case "team", "esports", "gaming", "academy", "challengers", "club":
			continue
		}
		out[token] = true
	}
	return out
}

func SpecifierKeys(specifiers string) []string {
	seen := map[string]bool{}
	for _, part := range strings.Split(specifiers, "|") {
		if key, _, ok := strings.Cut(part, "="); ok && strings.TrimSpace(key) != "" {
			seen[key] = true
		}
	}
	keys := make([]string, 0, len(seen))
	for key := range seen {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func ExtractStakeScope(specifiers, rawName string) string {
	if value := SpecifierValue(specifiers, "map"); value != "" {
		return "map" + value
	}
	if value := SpecifierValue(specifiers, "round"); value != "" {
		return "round" + value
	}
	if m := regexp.MustCompile(`(?i)Map\s+(\d+)`).FindStringSubmatch(rawName); len(m) > 1 {
		return "map" + m[1]
	}
	return "series"
}

func SpecifierValue(specifiers, key string) string {
	for _, part := range strings.Split(specifiers, "|") {
		k, v, ok := strings.Cut(part, "=")
		if ok && k == key {
			return v
		}
	}
	return ""
}

func NormalizedScopeKey(rawScope string) string {
	text := strings.ToLower(strings.TrimSpace(rawScope))
	if text == "" || text == "final" || text == "series" || text == "match" {
		return "series"
	}
	if m := mapRe.FindStringSubmatch(text); len(m) > 0 {
		if m[1] != "" {
			return "map" + m[1]
		}
		return "map" + m[2]
	}
	if m := roundRe.FindStringSubmatch(text); len(m) > 0 {
		if m[1] != "" {
			return "round" + m[1]
		}
		return "round" + m[2]
	}
	if m := rScopeRe.FindStringSubmatch(text); len(m) > 1 {
		return "map" + m[1]
	}
	return text
}

func ComparableScopePattern(rawScope string) string {
	key := NormalizedScopeKey(rawScope)
	if key == "series" {
		return "series"
	}
	if regexp.MustCompile(`^map\d+$`).MatchString(key) {
		return "map_n"
	}
	if regexp.MustCompile(`^round\d+$`).MatchString(key) {
		return "round_n"
	}
	return key
}

func TemplateOptionSignature(sig string) string {
	if strings.HasPrefix(sig, "team|") {
		return "team|*"
	}
	return sig
}

func optionMatches(template, raw string) bool {
	if template == "team|*" {
		return strings.HasPrefix(raw, "team|")
	}
	return template == raw
}

func normalizeMapSignature(value string) string {
	text := strings.ToLower(strings.TrimSpace(value))
	text = regexp.MustCompile(`\bmap\s*\d+\b`).ReplaceAllString(text, "map_n")
	text = regexp.MustCompile(`(^|\|)r\d+($|\|)`).ReplaceAllStringFunc(text, func(s string) string {
		return strings.ReplaceAll(regexp.MustCompile(`r\d+`).ReplaceAllString(s, "r_n"), "||", "|")
	})
	return text
}

func templateScopeMatches(template ProviderSignatureMapping, raw RawMarket) bool {
	scopePattern := ""
	if template.Market != nil {
		scopePattern = template.Market.ScopePattern
	}
	if scopePattern == "" {
		scopePattern = ComparableScopePattern(template.RawScopeSignature)
	}
	rawPattern := ComparableScopePattern(raw.RawScopeSignature)
	if scopePattern == "map_n" || scopePattern == "round_n" {
		return rawPattern == scopePattern && ComparableScopePattern(template.RawScopeSignature) == scopePattern
	}
	return template.RawScopeSignature == raw.RawScopeSignature
}

func templateMarketMatches(template ProviderSignatureMapping, raw RawMarket) bool {
	scopePattern := ""
	if template.Market != nil {
		scopePattern = template.Market.ScopePattern
	}
	if scopePattern == "" {
		scopePattern = ComparableScopePattern(template.RawScopeSignature)
	}
	if scopePattern == "map_n" {
		return normalizeMapSignature(template.RawMarketSignature) == normalizeMapSignature(raw.RawMarketSignature)
	}
	return template.RawMarketSignature == raw.RawMarketSignature
}

func TemplateMatchesRaw(template ProviderSignatureMapping, raw RawMarket) bool {
	if template.Provider != raw.Provider || NormalizeGameType(template.GameType) != NormalizeGameType(raw.GameType) {
		return false
	}
	if !templateScopeMatches(template, raw) || !templateMarketMatches(template, raw) {
		return false
	}
	if !optionMatches(template.RawOptionSignature, raw.RawOptionSignature) {
		return false
	}
	return customRulesMatch(template, raw)
}

func customRulesMatch(template ProviderSignatureMapping, raw RawMarket) bool {
	var sample map[string]any
	if len(template.SampleRawJSON) > 0 {
		_ = json.Unmarshal(template.SampleRawJSON, &sample)
	}
	for _, rule := range []string{template.CustomScopeKey, template.CustomMarketKey, template.CustomOptionKey} {
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(rule)), "field:") {
			continue
		}
		field := strings.TrimSpace(strings.SplitN(rule, ":", 2)[1])
		if field == "" {
			return false
		}
		if NormalizeName(fmt.Sprint(sample[field])) != NormalizeName(rawField(raw, field)) {
			return false
		}
	}
	return true
}

func rawField(raw RawMarket, field string) string {
	switch field {
	case "specifiers":
		return raw.Specifiers
	case "outcome_uuid":
		return raw.OutcomeUUID
	case "market_uuid":
		return raw.MarketUUID
	default:
		return ""
	}
}

func FindTemplate(templates []ProviderSignatureMapping, raw RawMarket) (ProviderSignatureMapping, bool) {
	for _, template := range templates {
		if TemplateMatchesRaw(template, raw) {
			return template, true
		}
	}
	return ProviderSignatureMapping{}, false
}

func ApplyTemplate(raw RawMarket, template ProviderSignatureMapping) RawMarket {
	raw.MappingID = template.ID
	raw.StandardMarketID = template.StandardMarketID
	raw.StandardMarketOptionID = template.StandardMarketOptionID
	if template.Market != nil && template.Option != nil {
		raw.StandardBetType = strings.ToLower(strings.TrimSpace(template.Market.BetType))
		if raw.StandardBetType == "handicap" {
			raw.LineKey = ExtractHandicapLineKey(template.Market.LinePolicy, raw)
		} else {
			raw.LineKey = ExtractLineKey(template.Market.LinePolicy, raw)
		}
		raw.StandardLabel = strings.TrimSpace(template.Market.DisplayName + " / " + template.Option.DisplayName)
	} else {
		raw.LineKey = ExtractLineKey("", raw)
	}
	if raw.LineKey == "" {
		raw.LineKey = "none"
	}
	raw.ScopeInstanceKey = NormalizedScopeKey(raw.RawScopeSignature)
	if raw.SelectionKey == "" {
		raw.SelectionKey = SelectionKey(raw)
	}
	return raw
}

func SelectionKey(raw RawMarket) string {
	kind, value, _ := strings.Cut(raw.RawOptionSignature, "|")
	if kind == "team" {
		if raw.OptionStandardTeamID > 0 {
			return "standard_team:" + strconv.FormatInt(raw.OptionStandardTeamID, 10)
		}
		return "unmapped_team:" + raw.Provider
	}
	if value == "" {
		value = raw.RawOptionSignature
	}
	return kind + ":" + value
}

func ExtractHandicapLineKey(policy string, raw RawMarket) string {
	if line := lastLineInText(raw.DisplayMarket); line != "" {
		return normalizeLine(line)
	}
	return ExtractLineKey(policy, raw)
}

func ExtractLineKey(policy string, raw RawMarket) string {
	switch strings.TrimSpace(policy) {
	case "", "none":
		return "none"
	case "value":
		return normalizeLine(raw.DisplayMarket)
	case "threshold":
		for _, key := range []string{"threshold", "handicap", "line"} {
			if value := SpecifierValue(raw.Specifiers, key); value != "" {
				return normalizeLine(value)
			}
		}
		if m := lineRe.FindString(raw.DisplayMarket); m != "" {
			return m
		}
		return "missing"
	default:
		if strings.HasPrefix(policy, "specifier:") {
			key := strings.TrimPrefix(policy, "specifier:")
			return normalizeLine(SpecifierValue(raw.Specifiers, key))
		}
		return "manual_review"
	}
}

func normalizeLine(value string) string {
	if m := lineRe.FindString(value); m != "" {
		return m
	}
	return NormalizeName(value)
}

func lastLineInText(value string) string {
	matches := lineRe.FindAllString(value, -1)
	if len(matches) == 0 {
		return ""
	}
	return matches[len(matches)-1]
}

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
func round6(v float64) float64 { return math.Round(v*1000000) / 1000000 }
