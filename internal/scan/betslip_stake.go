package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const stakeBetSlipTimeout = 75 * time.Second

func (a *App) OpenStakeBetSlip(ctx context.Context, req StakeBetSlipOpenRequest) (StakeBetSlipOpenResult, error) {
	req.ProviderMatchID = strings.TrimSpace(req.ProviderMatchID)
	req.RuntimeRef = strings.TrimSpace(req.RuntimeRef)
	if req.BetAmount < 0 {
		req.BetAmount = 0
	}
	if req.ProviderMatchID == "" || req.RuntimeRef == "" {
		return StakeBetSlipOpenResult{}, errors.New("missing stake fixture id or market runtime ref")
	}
	if err := validateStakeBetSlipRequest(req); err != nil {
		return StakeBetSlipOpenResult{}, err
	}
	market, ok, err := a.store.RawMarket("stake", req.ProviderMatchID, req.RuntimeRef)
	if err != nil {
		return StakeBetSlipOpenResult{}, err
	}
	if !ok {
		return StakeBetSlipOpenResult{}, errors.New("stake market not found")
	}
	if live, err := a.store.LiveMarkets(); err == nil {
		if current, exists := live[liveMarketKey("stake", req.ProviderMatchID, req.RuntimeRef)]; exists {
			market.Odds = current.Odds
			market.Available = current.Available
			market.Status = current.Status
			market.LastUpdate = current.LastUpdate
			market.UpdatedAt = current.UpdatedAt
		}
	}
	if req.Odds > 1 {
		market.Odds = req.Odds
	}
	target := stakeBetSlipTargetFromMarket(market)
	target.BetAmount = req.BetAmount
	result := StakeBetSlipOpenResult{
		URL:             target.URL,
		ProviderMatchID: req.ProviderMatchID,
		RuntimeRef:      req.RuntimeRef,
		Target:          target,
	}
	if target.URL == "" {
		result.Message = "Stake 比赛页 URL 缺失，请重新采集后重建扫描"
		return result, errors.New("stake url missing")
	}
	if target.OutcomeUUID == "" || target.MarketUUID == "" || target.FixtureProvider == "" {
		result.Message = "Stake 精确盘口 ID 缺失，请重新采集并重建扫描；为避免误点，已停止文字匹配点击"
		return result, errors.New("stake exact ids missing")
	}
	if err := validateStakeMatchURL(target.URL); err != nil {
		result.Message = "Stake 比赛页 URL 不合法"
		return result, err
	}
	var out string
	driver := normalizeBetSlipDriver(a.cfg.BetSlipDriver)
	if driver == betSlipDriverAuto {
		if runtime.GOOS == "darwin" {
			driver = betSlipDriverAppleScript
		} else {
			driver = betSlipDriverCDP
		}
	}
	if driver == betSlipDriverCDP {
		result.UnsupportedOS = runtime.GOOS
		out, err = runStakeBetSlipChromeCDP(ctx, a.cfg.ChromeCDPURL, target.URL, target)
		result.RawOutput = out
		if err != nil {
			if openErr := openExternalURL(ctx, target.URL); openErr != nil {
				result.Message = "Stake CDP 自动点击失败：" + err.Error() + "；并且打开官网页失败：" + openErr.Error()
				return result, nil
			}
			result.FallbackOpened = true
			result.Message = "已打开 Stake 英文比赛页；CDP 自动点击失败：" + err.Error() + "。请先用 --remote-debugging-port=9222 启动 Chrome"
			return result, nil
		}
	} else if driver == betSlipDriverAppleScript {
		if runtime.GOOS != "darwin" {
			result.UnsupportedOS = runtime.GOOS
			if openErr := openExternalURL(ctx, target.URL); openErr != nil {
				result.Message = "当前系统不支持 AppleScript，且打开 Stake 官网页失败：" + openErr.Error()
				return result, nil
			}
			result.FallbackOpened = true
			result.Message = "已打开 Stake 英文比赛页；AppleScript 驱动只能在 macOS 使用"
			return result, nil
		}
		out, err = runStakeBetSlipAppleScript(ctx, target.URL, target)
		result.RawOutput = out
		if err != nil {
			result.Message = err.Error()
			if strings.Contains(result.Message, "允许 Apple 事件中的 JavaScript") ||
				strings.Contains(result.Message, "JavaScript from Apple Events") {
				result.Message = "Chrome 未开启“允许 Apple 事件中的 JavaScript”。请在 Chrome 菜单栏打开：查看 -> 开发者 -> 允许 Apple 事件中的 JavaScript，然后重试。"
			}
			return result, err
		}
	} else {
		return result, fmt.Errorf("unsupported betslip driver: %s", driver)
	}
	var envelope struct {
		Language StakeBetSlipLanguage `json:"language"`
		Click    StakeBetSlipClick    `json:"click"`
		Verify   StakeBetSlipVerify   `json:"verify"`
		Fill     StakeBetSlipFill     `json:"fill"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		result.Message = "stake automation returned invalid response"
		return result, err
	}
	result.Language = envelope.Language
	result.Click = envelope.Click
	result.Verify = envelope.Verify
	result.Fill = envelope.Fill
	fillRequired := req.BetAmount > 0
	result.OK = envelope.Click.OK && envelope.Verify.OK && (!fillRequired || envelope.Fill.OK)
	if result.OK && fillRequired {
		result.Message = "Stake 投注单已打开并填入金额"
	} else if result.OK {
		result.Message = "Stake 投注单已打开并命中目标盘口"
	} else if !envelope.Click.OK {
		result.Message = "Stake 页面未找到目标盘口"
	} else if fillRequired && !envelope.Fill.OK {
		result.Message = "Stake 已命中目标盘口，但金额未能自动填入"
	} else {
		result.Message = "Stake 已点击目标盘口，但未能确认投注单内容"
	}
	return result, nil
}

func stakeBetSlipTargetFromMarket(market RawMarket) StakeBetSlipTarget {
	parts := splitDisplayMarket(market.DisplayMarket)
	target := StakeBetSlipTarget{
		RuntimeRef:      strings.TrimSpace(market.RuntimeRef),
		ProviderMatchID: strings.TrimSpace(market.ProviderMatchID),
		ProviderSlug:    strings.TrimSpace(market.ProviderMatchSlug),
		SportSlug:       strings.TrimSpace(market.ProviderSportSlug),
		GameType:        strings.TrimSpace(market.GameType),
		URL:             stakeMarketPageURL(market),
		FixtureProvider: strings.TrimSpace(market.StakeProvider),
		MarketUUID:      strings.TrimSpace(market.MarketUUID),
		OutcomeUUID:     strings.TrimSpace(market.OutcomeUUID),
		MarketExtID:     strings.TrimSpace(market.MarketExtID),
		OutcomeExtID:    strings.TrimSpace(market.OutcomeExtID),
		TemplateUUID:    strings.TrimSpace(market.TemplateUUID),
		TemplateExtID:   strings.TrimSpace(market.TemplateExtID),
		Specifiers:      strings.TrimSpace(market.Specifiers),
		ScopeKey:        strings.TrimSpace(market.ScopeInstanceKey),
		ScopeAliases:    stakeScopeAliases(market.ScopeInstanceKey),
		LineKey:         strings.TrimSpace(market.LineKey),
		MarketFamily:    betSlipMarketFamily(market),
		Odds:            market.Odds,
	}
	if len(parts) > 0 {
		target.Market = strings.TrimSpace(parts[0])
	}
	if len(parts) > 1 {
		target.Selection = strings.TrimSpace(strings.Join(parts[1:], " / "))
	}
	if target.Market == "" {
		target.Market = stakeMarketNameFromSignature(market.RawMarketSignature)
	}
	if target.Selection == "" {
		target.Selection = strings.TrimSpace(market.OptionProviderTeamName)
	}
	if target.Selection == "" {
		target.Selection = strings.TrimSpace(market.SelectionKey)
	}
	if line := strings.TrimSpace(market.LineKey); line != "" && line != "none" && !strings.Contains(target.Selection, line) {
		target.Selection = compactSpaces(target.Selection + " " + line)
	}
	target.MarketAliases = stakeMarketAliases(target.Market, market.RawMarketSignature, target.ScopeKey)
	target.SelectionAliases = stakeSelectionAliases(target.Selection, market)
	return target
}

func stakeMarketPageURL(market RawMarket) string {
	if market.ProviderURL != "" {
		return stakeEnglishSportsURL(market.ProviderURL)
	}
	if market.ProviderMatchSlug == "" {
		return ""
	}
	sport := firstNonEmpty(market.ProviderSportSlug, stakeSportSlugForGame(market.GameType))
	category := firstNonEmpty(market.ProviderCategorySlug, stakeDefaultCategorySlugForGame(market.GameType))
	tournament := market.ProviderTournamentSlug
	return stakeProviderEnglishURL(sport, category, tournament, market.ProviderMatchSlug)
}

func stakeProviderEnglishURL(sportSlug, categorySlug, tournamentSlug, fixtureSlug string) string {
	if fixtureSlug == "" {
		return ""
	}
	parts := []string{"sports"}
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

func stakeEnglishSportsURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	path := strings.TrimPrefix(u.Path, "/")
	if strings.HasPrefix(path, "zh/sports/") {
		u.Path = "/" + strings.TrimPrefix(path, "zh/")
	}
	return u.String()
}

func stakeSportSlugForGame(gameType string) string {
	switch NormalizeGameType(gameType) {
	case "CS2":
		return "counter-strike"
	case "LOL":
		return "league-of-legends"
	case "DOTA2":
		return "dota-2"
	case "VALORANT":
		return "valorant"
	default:
		return slugifyForURL(gameType)
	}
}

func stakeDefaultCategorySlugForGame(gameType string) string {
	switch NormalizeGameType(gameType) {
	case "CS2", "LOL", "DOTA2", "VALORANT":
		return "international-3"
	default:
		return ""
	}
}

func stakeMarketNameFromSignature(signature string) string {
	parts := strings.Split(signature, "|")
	if len(parts) >= 2 {
		return strings.TrimSpace(parts[1])
	}
	return strings.TrimSpace(signature)
}

func stakeScopeAliases(scope string) []string {
	normalized := strings.ToLower(strings.TrimSpace(scope))
	aliases := uniqueStrings(scope)
	if normalized == "" || normalized == "none" || normalized == "series" || normalized == "final" || normalized == "match" {
		return appendUnique(aliases, "Match", "Full Match", "比赛")
	}
	if strings.HasPrefix(normalized, "map") {
		digits := strings.TrimLeft(strings.TrimPrefix(normalized, "map"), "_- ")
		if digits != "" {
			if n, err := strconv.Atoi(digits); err == nil && n > 0 {
				aliases = appendUnique(aliases, fmt.Sprintf("Map %d", n), fmt.Sprintf("Map%d", n), fmt.Sprintf("地图%d", n))
			}
		}
	}
	return aliases
}

func stakeMarketAliases(market, signature, scope string) []string {
	aliases := uniqueStrings(market, stakeMarketNameFromSignature(signature))
	normalizedMarket := strings.ToLower(market + " " + signature)
	mapNumber := mapNumberFromScopeOrText(scope, market+" "+signature)
	mapPrefix := ""
	cnMapPrefix := ""
	if mapNumber > 0 {
		mapPrefix = fmt.Sprintf("Map %d ", mapNumber)
		cnMapPrefix = fmt.Sprintf("地图%d", mapNumber)
	}
	if strings.Contains(normalizedMarket, "match winner") {
		aliases = appendUnique(aliases, "Match Winner - Twoway", "比赛获胜者 - Two 路线", "比赛获胜者")
	}
	if strings.Contains(normalizedMarket, "winner") && strings.Contains(normalizedMarket, "twoway") && mapNumber > 0 {
		aliases = appendUnique(aliases,
			fmt.Sprintf("Map %d Winner - Twoway", mapNumber),
			fmt.Sprintf("地图%d获胜者 - Two 路线", mapNumber),
			fmt.Sprintf("地图%d获胜者", mapNumber),
		)
	}
	if strings.Contains(normalizedMarket, "winner") && strings.Contains(normalizedMarket, "three") && mapNumber > 0 {
		aliases = appendUnique(aliases,
			fmt.Sprintf("Map %d Winner - Threeway", mapNumber),
			fmt.Sprintf("地图%d获胜者 - Three 路线", mapNumber),
			fmt.Sprintf("地图%d获胜者", mapNumber),
		)
	}
	if strings.Contains(normalizedMarket, "handicap") && strings.Contains(normalizedMarket, "kill") {
		aliases = appendUnique(aliases,
			"Kill Handicap", "Kills Handicap", "击杀让分", "比赛击杀让分盘", "击杀让分盘",
			compactSpaces(mapPrefix+"Kill Handicap"),
		)
	} else if strings.Contains(normalizedMarket, "handicap") {
		aliases = appendUnique(aliases,
			"Map Handicap", "地图让分",
			compactSpaces(mapPrefix+"Handicap"),
			cnMapPrefix+"让分",
			cnMapPrefix+"地图让分",
		)
	}
	if strings.Contains(normalizedMarket, "total maps") {
		aliases = appendUnique(aliases, "Total Maps", "地图总数", "总地图数", "比赛地图数")
	}
	if strings.Contains(normalizedMarket, "total") && strings.Contains(normalizedMarket, "round") {
		aliases = appendUnique(aliases, "Total Rounds", "回合总数", "总回合数")
	}
	if strings.Contains(normalizedMarket, "total") && strings.Contains(normalizedMarket, "kill") {
		aliases = appendUnique(aliases, "Total Kills", "击杀总数", "总击杀")
	}
	if strings.Contains(normalizedMarket, "correct") && strings.Contains(normalizedMarket, "score") {
		aliases = appendUnique(aliases, "Correct Map Score", "Correct Score", "正确地图比分", "正确比分")
	}
	if strings.Contains(normalizedMarket, "pistol") {
		round := pistolRoundFromText(market + " " + signature)
		if round == 0 {
			round = 1
		}
		cnRound := chinesePistolRoundName(round)
		aliases = appendUnique(aliases,
			compactSpaces(mapPrefix+fmt.Sprintf("Pistol Round %d Winner", round)),
			compactSpaces(mapPrefix+fmt.Sprintf("- Pistol Round %d Winner", round)),
			cnMapPrefix+fmt.Sprintf("第 %d 手枪局获胜者", round),
			cnMapPrefix+fmt.Sprintf("第%d手枪局获胜者", round),
			fmt.Sprintf("第 %d 手枪局获胜者", round),
			fmt.Sprintf("第%d手枪局获胜者", round),
			fmt.Sprintf("手枪回合%d 获胜者", round),
			fmt.Sprintf("手枪回合%d获胜者", round),
			fmt.Sprintf("手枪回合 %d 获胜者", round),
		)
		if cnRound != "" {
			aliases = appendUnique(aliases,
				"第"+cnRound+"个手枪局获胜者",
				"第"+cnRound+"手枪局获胜者",
			)
		}
		if mapNumber > 0 {
			aliases = appendUnique(aliases,
				compactSpaces(fmt.Sprintf("Pistol Round %d Winner - Map %d", round, mapNumber)),
				fmt.Sprintf("手枪回合%d 获胜者 - 地图 %d", round, mapNumber),
				fmt.Sprintf("手枪回合%d获胜者 - 地图 %d", round, mapNumber),
				fmt.Sprintf("手枪回合 %d 获胜者 - 地图 %d", round, mapNumber),
				fmt.Sprintf("第 %d 手枪局获胜者 - 地图 %d", round, mapNumber),
				fmt.Sprintf("第%d手枪局获胜者 - 地图 %d", round, mapNumber),
			)
			if cnRound != "" {
				aliases = appendUnique(aliases,
					cnRound+fmt.Sprintf("手枪局获胜者 - 地图 %d", mapNumber),
					"第"+cnRound+fmt.Sprintf("个手枪局获胜者 - 地图 %d", mapNumber),
				)
			}
		}
	}
	if strings.Contains(normalizedMarket, "blood") || strings.Contains(normalizedMarket, "一血") || strings.Contains(normalizedMarket, "首杀") {
		aliases = appendUnique(aliases,
			compactSpaces(mapPrefix+"1st Blood"),
			compactSpaces(mapPrefix+"First Blood"),
			cnMapPrefix+"一血",
			cnMapPrefix+"首杀",
			cnMapPrefix+"首先击杀",
			"获得第一滴血",
			cnMapPrefix+"获得第一滴血",
			"一血",
			"首杀",
		)
	}
	if strings.Contains(normalizedMarket, "odd/even") || strings.Contains(normalizedMarket, "odd even") || strings.Contains(normalizedMarket, "单双") {
		aliases = appendUnique(aliases, "Odd/Even", "Odd Even", "单双")
		if strings.Contains(normalizedMarket, "kill") || strings.Contains(normalizedMarket, "击杀") {
			aliases = appendUnique(aliases,
				compactSpaces(mapPrefix+"Odd/Even Kills"),
				compactSpaces(mapPrefix+"Odd Even Kills"),
				cnMapPrefix+"击杀数单双",
				cnMapPrefix+"总击杀数单双",
				cnMapPrefix+"总杀伤力",
				"击杀数单双",
				"总击杀数单双",
				"总杀伤力",
			)
		}
		if strings.Contains(normalizedMarket, "round") || strings.Contains(normalizedMarket, "回合") {
			aliases = appendUnique(aliases,
				compactSpaces(mapPrefix+"Total Rounds Odd/Even"),
				compactSpaces(mapPrefix+"Odd/Even Rounds"),
				cnMapPrefix+"回合数单双",
				cnMapPrefix+"总回合数单双",
				"回合数单双",
				"总回合数单双",
			)
		}
	}
	if strings.Contains(normalizedMarket, "baron") {
		aliases = appendUnique(aliases,
			compactSpaces(mapPrefix+"1st Baron"),
			cnMapPrefix+"首个纳什男爵",
			cnMapPrefix+"首个男爵",
			cnMapPrefix+"第一条男爵",
			"击杀第一个男爵",
			"第一个男爵",
			"击杀第一条男爵",
			"击杀第一个纳什男爵",
			"击杀第一条大龙",
			"第一条大龙",
		)
	}
	if strings.Contains(normalizedMarket, "dragon") {
		aliases = appendUnique(aliases,
			compactSpaces(mapPrefix+"1st Dragon"),
			cnMapPrefix+"首条小龙",
			cnMapPrefix+"第一条小龙",
			"击杀第一个小龙",
			"击杀第一条小龙",
			"第一个小龙",
			"第一条小龙",
			"首条飞龙",
		)
	}
	if strings.Contains(normalizedMarket, "tower") {
		aliases = appendUnique(aliases,
			compactSpaces(mapPrefix+"1st Tower"),
			cnMapPrefix+"首座防御塔",
			cnMapPrefix+"第一座塔",
			"摧毁第一座防御塔",
			"第一座防御塔",
			"摧毁第一座塔",
			"第一座塔",
			"首座塔",
		)
	}
	return aliases
}

func stakeSelectionAliases(selection string, market RawMarket) []string {
	aliases := uniqueStrings(selection, market.OptionProviderTeamName, market.OptionStandardTeamName)
	line := strings.TrimSpace(market.LineKey)
	if line != "" && line != "none" {
		for _, base := range []string{market.OptionProviderTeamName, market.OptionStandardTeamName} {
			base = strings.TrimSpace(base)
			if base == "" {
				continue
			}
			aliases = appendUnique(aliases,
				compactSpaces(base+" "+line),
				compactSpaces(base+" ("+line+")"),
				compactSpaces(base+" "+strings.TrimPrefix(line, "+")),
			)
		}
	}
	normalizedSelection := strings.ToLower(selection)
	if strings.Contains(selection, "大于") || strings.Contains(normalizedSelection, "over") {
		line := lastDecimalText(selection)
		aliases = appendUnique(aliases, strings.ReplaceAll(selection, "大于", "Over"), "大", compactSpaces("大 "+line), "大"+line)
	}
	if strings.Contains(selection, "小于") || strings.Contains(normalizedSelection, "under") {
		line := lastDecimalText(selection)
		aliases = appendUnique(aliases, strings.ReplaceAll(selection, "小于", "Under"), "小", compactSpaces("小 "+line), "小"+line)
	}
	switch {
	case normalizedSelection == "odd" || strings.Contains(normalizedSelection, " odd"):
		aliases = appendUnique(aliases, "Odd", "单", "奇", "奇数")
	case normalizedSelection == "even" || strings.Contains(normalizedSelection, " even"):
		aliases = appendUnique(aliases, "Even", "双", "偶", "偶数")
	}
	return aliases
}

func lastDecimalText(value string) string {
	fields := strings.FieldsFunc(value, func(r rune) bool {
		return !((r >= '0' && r <= '9') || r == '.')
	})
	for i := len(fields) - 1; i >= 0; i-- {
		if strings.TrimSpace(fields[i]) != "" {
			return strings.TrimSpace(fields[i])
		}
	}
	return ""
}

func mapNumberFromScopeOrText(scope, text string) int {
	normalized := strings.ToLower(strings.TrimSpace(scope))
	if strings.HasPrefix(normalized, "map") {
		digits := strings.TrimLeft(strings.TrimPrefix(normalized, "map"), "_- ")
		if n, err := strconv.Atoi(digits); err == nil && n > 0 {
			return n
		}
	}
	lower := strings.ToLower(text)
	for i := 1; i <= 7; i++ {
		if strings.Contains(lower, fmt.Sprintf("map %d", i)) || strings.Contains(lower, fmt.Sprintf("map%d", i)) || strings.Contains(text, fmt.Sprintf("地图%d", i)) {
			return i
		}
	}
	return 0
}

func pistolRoundFromText(text string) int {
	lower := strings.ToLower(text)
	for i := 1; i <= 2; i++ {
		if strings.Contains(lower, fmt.Sprintf("pistol round %d", i)) ||
			strings.Contains(lower, ordinal(i)+" pistol") ||
			strings.Contains(text, fmt.Sprintf("手枪回合%d", i)) ||
			strings.Contains(text, fmt.Sprintf("手枪回合 %d", i)) ||
			strings.Contains(text, fmt.Sprintf("第%d手枪", i)) ||
			strings.Contains(text, fmt.Sprintf("第 %d 手枪", i)) {
			return i
		}
	}
	if strings.Contains(text, "第一手枪") || strings.Contains(text, "第一个手枪") {
		return 1
	}
	if strings.Contains(text, "第二手枪") || strings.Contains(text, "第二个手枪") {
		return 2
	}
	return 0
}

func chinesePistolRoundName(round int) string {
	switch round {
	case 1:
		return "一"
	case 2:
		return "二"
	default:
		return ""
	}
}

func ordinal(value int) string {
	switch value {
	case 1:
		return "1st"
	case 2:
		return "2nd"
	case 3:
		return "3rd"
	default:
		return fmt.Sprintf("%dth", value)
	}
}

func slugifyForURL(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	lastDash := false
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func runStakeBetSlipAppleScript(ctx context.Context, matchURL string, target StakeBetSlipTarget) (string, error) {
	timeoutCtx, cancel := context.WithTimeout(ctx, stakeBetSlipTimeout)
	defer cancel()
	clickJS, err := stakeClickJavaScript(target)
	if err != nil {
		return "", err
	}
	exactJS, err := stakeExactSessionBetJavaScript(target)
	if err != nil {
		return "", err
	}
	readyJS, err := stakeReadyJavaScript(target)
	if err != nil {
		return "", err
	}
	languageJS, err := stakeForceEnglishJavaScript()
	if err != nil {
		return "", err
	}
	verifyJS, err := stakeVerifyJavaScript(target)
	if err != nil {
		return "", err
	}
	fillJS, err := stakeFillAmountJavaScript(target)
	if err != nil {
		return "", err
	}
	script := fmt.Sprintf(`
tell application "Google Chrome"
	activate
	if (count of windows) = 0 then make new window
	set targetWindow to make new window
	tell targetWindow
		set URL of active tab to %s
		set targetTab to active tab
		set active tab index to 1
	end tell
	try
		set bounds of targetWindow to {25, 45, 1510, 930}
	end try
	set index of targetWindow to 1
	repeat with i from 1 to 80
		if loading of targetTab is false then exit repeat
		delay 0.25
	end repeat
	repeat with i from 1 to 60
		tell targetTab to set buttonCount to execute javascript "String(document.querySelectorAll('button').length)"
		if buttonCount is not "0" then exit repeat
		delay 0.4
	end repeat
	set languageResult to "{\"ok\":false,\"error\":\"not_attempted\"}"
	try
		tell targetTab to set languageResult to execute javascript %s
	end try
	if languageResult contains "\"clicked\":true" then
		delay 2
		repeat with i from 1 to 80
			if loading of targetTab is false then exit repeat
			delay 0.25
		end repeat
		repeat with i from 1 to 60
			tell targetTab to set buttonCount to execute javascript "String(document.querySelectorAll('button').length)"
			if buttonCount is not "0" then exit repeat
			delay 0.4
		end repeat
	end if
	set currentURL to URL of targetTab
	if currentURL contains "/zh/sports/" then
		set URL of targetTab to %s
		repeat with i from 1 to 80
			if loading of targetTab is false then exit repeat
			delay 0.25
		end repeat
		repeat with i from 1 to 60
			tell targetTab to set buttonCount to execute javascript "String(document.querySelectorAll('button').length)"
			if buttonCount is not "0" then exit repeat
			delay 0.4
		end repeat
		set languageResult to "{\"ok\":true,\"forced\":\"en\",\"clicked\":true,\"reloaded_url\":\"" & (URL of targetTab) & "\"}"
	end if
	repeat with i from 1 to 60
		tell targetTab to set readyState to execute javascript %s
		if readyState is "true" then exit repeat
		delay 0.5
	end repeat
	set clickResult to "{\"ok\":false,\"error\":\"not_attempted\"}"
	set verifyResult to "{\"ok\":false,\"slip_text\":\"\"}"
	try
		tell targetTab to set clickResult to execute javascript %s
	end try
	if clickResult contains "\"ok\":true" then
		set URL of targetTab to %s
		repeat with i from 1 to 80
			if loading of targetTab is false then exit repeat
			delay 0.25
		end repeat
		repeat with i from 1 to 60
			tell targetTab to set readyState to execute javascript %s
			if readyState is "true" then exit repeat
			delay 0.5
		end repeat
		repeat with i from 1 to 30
			tell targetTab to set verifyResult to execute javascript %s
			if verifyResult contains "\"ok\":true" then exit repeat
			delay 0.5
		end repeat
	end if
	if verifyResult does not contain "\"ok\":true" then
		repeat with i from 1 to 45
			tell targetTab to set clickResult to execute javascript %s
			if clickResult contains "\"ok\":true" then
				delay 0.7
				tell targetTab to set verifyResult to execute javascript %s
				if verifyResult contains "\"ok\":true" then exit repeat
			end if
			delay 0.5
		end repeat
	end if
	if verifyResult does not contain "\"ok\":true" then
		repeat with i from 1 to 30
			tell targetTab to set verifyResult to execute javascript %s
			if verifyResult contains "\"ok\":true" then exit repeat
			delay 0.5
		end repeat
	end if
	set fillResult to "{\"ok\":true,\"skipped\":true}"
	repeat with i from 1 to 30
		tell targetTab to set fillResult to execute javascript %s
		if fillResult contains "\"ok\":true" then exit repeat
		delay 0.5
	end repeat
	return "{\"language\":" & languageResult & ",\"click\":" & clickResult & ",\"verify\":" & verifyResult & ",\"fill\":" & fillResult & "}"
end tell
`, appleScriptString(matchURL), appleScriptString(languageJS), appleScriptString(matchURL), appleScriptString(readyJS), appleScriptString(exactJS), appleScriptString(matchURL), appleScriptString(readyJS), appleScriptString(verifyJS), appleScriptString(clickJS), appleScriptString(verifyJS), appleScriptString(verifyJS), appleScriptString(fillJS))
	cmd := exec.CommandContext(timeoutCtx, "osascript")
	cmd.Stdin = strings.NewReader(script)
	output, err := cmd.CombinedOutput()
	out := strings.TrimSpace(string(output))
	if timeoutCtx.Err() != nil {
		return out, timeoutCtx.Err()
	}
	if err != nil {
		if out != "" {
			return out, fmt.Errorf("%w: %s", err, out)
		}
		return out, err
	}
	return out, nil
}

func stakeReadyJavaScript(target StakeBetSlipTarget) (string, error) {
	body, err := json.Marshal(target)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`(() => {
const target = %s;
const normalize = (value) => String(value || "").replace(/\s+/g, " ").trim();
const body = normalize(document.body.innerText || document.body.textContent || "");
return String(body.length > 120 && document.querySelectorAll("button").length > 0);
})()`, string(body)), nil
}

func stakeForceEnglishJavaScript() (string, error) {
	return `(() => {
const setValue = (store, key, value) => {
  try { store.setItem(key, value); } catch (_) {}
};
const setCookie = (key, value) => {
  try {
    document.cookie = key + "=" + encodeURIComponent(value) + "; path=/; max-age=31536000; SameSite=Lax";
  } catch (_) {}
};
const languageKeys = [
  "locale",
  "language",
  "lng",
  "i18nextLng",
  "preferredLanguage",
  "preferred_language",
  "stake:locale",
  "stake:language",
  "stake_locale",
  "stake_language"
];
for (const key of languageKeys) {
  setValue(localStorage, key, "en");
  setValue(sessionStorage, key, "en");
}
for (const key of ["locale", "language", "lng", "i18nextLng"]) {
  setCookie(key, "en");
}
const body = String(document.body?.innerText || "");
const shouldSwitch = location.pathname.startsWith("/zh/") || /语言：\s*中文|Language:\s*Chinese/i.test(body);
const englishButton = document.querySelector("[data-testid='sidebar-language-toggle-locale-en']");
let clicked = false;
if (shouldSwitch && englishButton) {
  try {
    englishButton.click();
    clicked = true;
  } catch (_) {}
}
return JSON.stringify({ok: true, forced: "en", clicked, path: location.pathname});
})()`, nil
}

func stakeClickJavaScript(target StakeBetSlipTarget) (string, error) {
	return stakeLegacyTextClickJavaScript(target)
}

func stakeExactSessionBetJavaScript(target StakeBetSlipTarget) (string, error) {
	body, err := json.Marshal(target)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`(() => {
const target = %s;
const normalize = (value) => String(value || "").replace(/\s+/g, " ").trim();
const odds = Number(target.odds || 0);
const stake = Number(target.bet_amount || 0);
const sportSlug = normalize(target.sport_slug || "");
const gameType = normalize(target.game_type || "");
const outcomeId = normalize(target.outcome_uuid || "");
const eventId = normalize(target.provider_match_id || "");
const provider = normalize(target.fixture_provider || "");
if (!outcomeId || !eventId || !provider) {
  return JSON.stringify({ok: false, error: "missing_exact_id", outcome_id: outcomeId, event_id: eventId, provider});
}
if (!(odds > 1)) {
  return JSON.stringify({ok: false, error: "invalid_odds", odds});
}
const sportName = gameType || sportSlug || "esports";
const sportInfo = {
  slug: sportSlug,
  id: "",
  name: sportName,
  allGroups: [
    {name: "main", translation: "Main", rank: 1124, templates: []},
    {name: "maps", translation: "Maps", rank: 749, templates: []},
    {name: "players", translation: "Players", rank: 374.5, templates: []},
    {name: "winner", translation: "Winner", rank: 0, templates: []},
    {name: "threeway", translation: "Three Way", rank: 0, templates: []},
    {name: "total", translation: "Total", rank: 0, templates: []},
    {name: "handicap", translation: "Handicap", rank: 0, templates: []}
  ],
  contentNotes: []
};
const bet = {
  id: outcomeId,
  type: "sportBet",
  outcomeId,
  stake: stake > 0 ? Number(stake.toFixed(2)) : 0,
  odds,
  acceptedOdds: odds,
  eventId,
  provider,
  sportInfo,
  analyticsProperties: {isPromotionBet: false},
  fetching: false,
  fixtureStatus: "active"
};
try {
  sessionStorage.setItem("betPrePlacementStore", JSON.stringify([bet]));
} catch (error) {
  return JSON.stringify({ok: false, error: "session_storage_failed", detail: String(error)});
}
let stored = [];
try {
  stored = JSON.parse(sessionStorage.getItem("betPrePlacementStore") || "[]");
} catch (_) {}
const storedOK = stored.some((item) => normalize(item && item.outcomeId) === outcomeId && normalize(item && item.eventId) === eventId && normalize(item && item.provider) === provider);
return JSON.stringify({
  ok: storedOK,
  error: storedOK ? "" : "store_verify_failed",
  exact_store_ok: storedOK,
  button_text: "exact outcome id",
  context_text: "sessionStorage.betPrePlacementStore",
  candidates: storedOK ? 1 : 0,
  odds_matched: true,
  selection_matched: true,
  outcome_id: outcomeId,
  market_id: normalize(target.market_uuid || ""),
  event_id: eventId,
  provider
});
})()`, string(body)), nil
}

func stakeLegacyTextClickJavaScript(target StakeBetSlipTarget) (string, error) {
	body, err := json.Marshal(target)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`(() => {
	const target = %s;
	const normalize = (value) => String(value || "").replace(/\s+/g, " ").trim();
	const loose = (value) => normalize(value).toLowerCase();
const contains = (haystack, needle) => !needle || loose(haystack).includes(loose(needle));
const containsAny = (haystack, values) => {
  const list = (values || []).map(normalize).filter(Boolean);
  if (!list.length) return true;
  return list.some((value) => contains(haystack, value));
};
const elementText = (node) => normalize(node?.innerText || node?.textContent || "");
const elementMeta = (node) => normalize([
  node?.getAttribute?.("aria-label"),
  node?.getAttribute?.("title"),
  node?.getAttribute?.("data-testid"),
  node?.getAttribute?.("data-test"),
  node?.getAttribute?.("data-analytics"),
].join(" "));
const oddsMatch = (text) => {
  const odds = Number(target.odds || 0);
  if (!(odds > 1)) return true;
  const values = (text.match(/\d+(?:\.\d+)?/g) || []).map(Number);
  return values.some((value) => Math.abs(value - odds) <= 0.08);
};
const marketLabels = [target.market].concat(target.market_aliases || []).filter(Boolean);
const selectionLabels = [target.selection].concat(target.selection_aliases || []).filter(Boolean);
const scopeLabels = (target.scope_aliases || []).filter(Boolean);
const marketKind = loose([target.market].concat(target.market_aliases || []).join(" "));
const marketFamily = loose(target.market_family || "");
const targetLineNumber = (() => {
  const lineFamilies = ["map_handicap", "kill_handicap", "total_maps", "total_rounds", "total_kills"];
  const lineSource = normalize(target.line_key || (lineFamilies.includes(marketFamily) ? target.selection : ""));
  const values = lineSource.match(/[+-]?\d+(?:\.\d+)?/g) || [];
  if (!values.length) return 0;
  const parsed = Number(values[values.length - 1]);
  return Number.isFinite(parsed) ? Math.abs(parsed) : 0;
})();
const needsExactLine = targetLineNumber > 0;
const lineMatches = (text) => {
  if (!needsExactLine) return true;
  const values = (String(text || "").match(/[+-]?\d+(?:\.\d+)?/g) || []).map(Number);
  return values.some((value) => Number.isFinite(value) && Math.abs(Math.abs(value) - targetLineNumber) <= 0.001);
};
const textHasAny = (text, terms) => terms.some((term) => loose(text).includes(loose(term)));
const forbiddenMarketText = (text) => {
  const value = loose(text);
  if (marketFamily === "map_handicap") return textHasAny(value, ["击杀", "kill", "kills", "kill handicap", "比赛击杀", "总击杀", "回合让分", "round handicap"]);
  if (marketFamily === "kill_handicap") return textHasAny(value, ["地图让分", "map handicap"]) && !textHasAny(value, ["击杀", "kill"]);
  if (marketFamily === "total_maps") return textHasAny(value, ["击杀", "kill", "round", "回合", "比分", "score", "让分", "handicap"]);
  if (marketFamily === "total_rounds") return textHasAny(value, ["击杀", "kill", "地图总数", "total maps", "比分", "score", "让分", "handicap"]);
  if (marketFamily === "map_winner") return textHasAny(value, ["手枪", "pistol", "first blood", "1st blood", "一血", "首杀", "baron", "dragon", "tower", "男爵", "大龙", "小龙", "防御塔", "让分", "handicap", "总数", "total", "比分", "score"]);
  if (marketFamily === "match_winner") return textHasAny(value, ["手枪", "pistol", "first blood", "1st blood", "一血", "首杀", "baron", "dragon", "tower", "男爵", "大龙", "小龙", "防御塔", "让分", "handicap", "总数", "total", "比分", "score"]);
  return false;
};
const familyTextOK = (text) => {
  if (!marketFamily || marketFamily === "unknown") return true;
  switch (marketFamily) {
    case "map_handicap":
      return textHasAny(text, ["handicap", "让分"]) && !textHasAny(text, ["kill", "击杀"]);
    case "kill_handicap":
      return textHasAny(text, ["kill handicap", "击杀让分", "比赛击杀"]);
    case "total_maps":
      return textHasAny(text, ["total maps", "地图总数", "总地图", "比赛地图数"]);
    case "total_rounds":
      return textHasAny(text, ["total rounds", "回合总数", "总回合"]);
    case "total_kills":
      return textHasAny(text, ["total kills", "击杀总数", "总击杀"]);
    case "correct_score":
      return textHasAny(text, ["correct score", "correct map score", "正确比分", "正确地图比分"]);
    case "pistol_winner":
      return textHasAny(text, ["pistol", "手枪"]);
    case "first_blood":
      return textHasAny(text, ["blood", "一血", "首杀", "首先击杀", "第一滴血"]);
    case "first_baron":
      return textHasAny(text, ["baron", "男爵", "大龙", "纳什"]);
    case "first_dragon":
      return textHasAny(text, ["dragon", "小龙", "飞龙"]);
    case "first_tower":
      return textHasAny(text, ["tower", "防御塔", "首塔"]);
    case "odd_even_kills":
      return textHasAny(text, ["odd/even", "odd even", "单双", "击杀数单双", "总击杀数单双", "总杀伤力", "total rounds", "回合数单双", "总回合数单双"]);
    case "map_winner":
      return textHasAny(text, ["winner", "获胜者"]) && !forbiddenMarketText(text);
    case "match_winner":
      return textHasAny(text, ["winner", "获胜者"]) && !forbiddenMarketText(text);
    default:
      return true;
  }
};
const comparable = (value) => loose(value).replace(/[()]/g, " ").replace(/\+/g, " ").replace(/\s+/g, " ").trim();
const comparableContainsAny = (haystack, values) => {
  const value = comparable(haystack);
  return (values || []).map(comparable).filter(Boolean).some((needle) => value.includes(needle));
};
const targetTextOK = (text) => containsAny(text, marketLabels) && familyTextOK(text) && (containsAny(text, selectionLabels) || comparableContainsAny(text, selectionLabels)) && lineMatches(text) && !forbiddenMarketText(text);
const clickCookie = () => {
  for (const button of Array.from(document.querySelectorAll("button"))) {
    const text = elementText(button);
    if (["接受", "Accept", "同意"].some((label) => text === label || text.includes(label))) {
      try { button.click(); } catch (_) {}
      return;
    }
  }
};
clickCookie();
const scrollRoots = () => Array.from(document.querySelectorAll("body *"))
  .filter((node) => {
    if (!node || node === document.body || node === document.documentElement) return false;
    const rect = node.getBoundingClientRect?.();
    if (!rect || rect.width < 260 || rect.height < 220) return false;
    if (node.scrollHeight <= node.clientHeight + 120) return false;
    const cls = String(node.className || "");
    const style = window.getComputedStyle ? window.getComputedStyle(node) : null;
    const scrollish = cls.includes("scroll") || !style || ["auto", "scroll", "overlay"].includes(style.overflowY);
    return scrollish;
  })
  .sort((a, b) => {
    const aText = elementText(a);
    const bText = elementText(b);
    const aScore = (aText.includes("Map 1") || aText.includes("地图") || aText.includes("主页") ? 100000 : 0) + a.scrollHeight;
    const bScore = (bText.includes("Map 1") || bText.includes("地图") || bText.includes("主页") ? 100000 : 0) + b.scrollHeight;
    return bScore - aScore;
  });
const primaryScrollRoot = () => scrollRoots()[0] || null;
const resetPrimaryScroll = () => {
  const root = primaryScrollRoot();
  if (!root) return null;
  root.scrollTop = 0;
  root.dispatchEvent(new Event("scroll", {bubbles: true}));
  return {scroll_top: Math.round(root.scrollTop), scroll_height: root.scrollHeight};
};
const scrollElementIntoView = (element) => {
  const root = primaryScrollRoot();
  if (root && root.contains(element)) {
    const rootRect = root.getBoundingClientRect();
    const rect = element.getBoundingClientRect();
    const next = root.scrollTop + rect.top - rootRect.top - Math.max(80, root.clientHeight / 2 - rect.height / 2);
    root.scrollTop = Math.max(0, Math.min(root.scrollHeight - root.clientHeight, next));
    root.dispatchEvent(new Event("scroll", {bubbles: true}));
    return {root: true, scroll_top: Math.round(root.scrollTop)};
  }
  try { element.scrollIntoView({block: "center", inline: "center"}); } catch (_) {}
  return {root: false};
};
const pointerClick = (element) => {
  const rect = element.getBoundingClientRect();
  const eventOptions = {
    bubbles: true,
    cancelable: true,
    composed: true,
    clientX: rect.left + rect.width / 2,
    clientY: rect.top + rect.height / 2,
    button: 0,
    buttons: 1,
    pointerId: 1,
    pointerType: "mouse",
  };
  for (const type of ["pointerover", "mouseover", "pointerdown", "mousedown", "pointerup", "mouseup", "click"]) {
    const EventClass = type.startsWith("pointer") && window.PointerEvent ? PointerEvent : MouseEvent;
    element.dispatchEvent(new EventClass(type, eventOptions));
  }
};
const viewportPoint = (element) => {
  const rect = element.getBoundingClientRect();
  return {x: rect.left + rect.width / 2, y: rect.top + rect.height / 2};
};
const ensureScopeTab = () => {
  const scope = loose(target.scope_key || "");
  const match = scope.match(/^map[_\s-]*(\d+)/);
  if (!match) return {needed: false};
  const mapNumber = Number(match[1] || 0);
  if (!(mapNumber > 0)) return {needed: false};
  const testID = "tab-map-" + mapNumber;
  const tab = document.querySelector('button[data-testid="' + testID + '"]');
  if (!tab) return {needed: true, clicked: false, missing: true, testid: testID};
  const selected = tab.getAttribute("aria-selected") === "true" || String(tab.className || "").includes("!state-layer-base");
  if (!selected) {
    try {
      const scroll = scrollElementIntoView(tab);
      const point = viewportPoint(tab);
      pointerClick(tab);
      const reset = resetPrimaryScroll();
      window.__scanStakeActiveScopeKey = scope;
      return {needed: true, clicked: true, testid: testID, scroll, reset, viewport_x: Math.round(point.x), viewport_y: Math.round(point.y)};
    } catch (error) {
      return {needed: true, clicked: false, error: String(error), testid: testID};
    }
  }
  if (String(window.__scanStakeActiveScopeKey || "") !== scope) {
    window.__scanStakeActiveScopeKey = scope;
    const reset = resetPrimaryScroll();
    return {needed: true, clicked: false, selected: true, reset, testid: testID};
  }
  return {needed: true, clicked: false, selected: true, testid: testID};
};
const scopeTab = ensureScopeTab();
const alreadySelected = () => {
	const body = elementText(document.body);
	const slipIndex = Math.max(body.lastIndexOf("投注单"), body.lastIndexOf("Bet Slip"), body.lastIndexOf("单注"));
	if (slipIndex < 0) return false;
	const slipText = body.slice(slipIndex, slipIndex + 1200);
	return targetTextOK(slipText);
};
const hasExistingSlipItem = () => {
	const body = elementText(document.body);
	const slipIndex = Math.max(body.lastIndexOf("投注单"), body.lastIndexOf("Bet Slip"), body.lastIndexOf("单注"));
	if (slipIndex < 0) return false;
	const slipText = body.slice(slipIndex, slipIndex + 1200);
	if (/投注单为空|bet slip is empty|empty/i.test(slipText)) return false;
	return /单注|single|投注单\s*\d+/i.test(slipText);
};
if (alreadySelected()) {
  return JSON.stringify({ok: true, candidates: 1, button_text: "already selected", context_text: "target already exists in bet slip"});
}
if (scopeTab.clicked) {
  return JSON.stringify({ok: false, error: "scope_tab_switched", candidates: 0, scope_tab: scopeTab});
}
const buttonAria = (button) => normalize(button?.getAttribute?.("aria-label") || "");
const buttonMatchesSelection = (button) => {
  const aria = buttonAria(button);
  const label = normalize(aria + " " + elementText(button) + " " + elementMeta(button));
  if (aria) {
    if (!lineMatches(aria)) return false;
    if (containsAny(aria, selectionLabels) || comparableContainsAny(aria, selectionLabels)) return true;
    const normalizedSelection = loose(target.selection || "");
    const normalizedAria = loose(aria);
    if ((normalizedSelection.includes("under") || normalizedSelection.includes("小于")) && /\bunder\b|小于|小\s*\d|低于/.test(normalizedAria)) return true;
    if ((normalizedSelection.includes("over") || normalizedSelection.includes("大于")) && /\bover\b|大于|大\s*\d|高于/.test(normalizedAria)) return true;
    return false;
  }
  if ((containsAny(label, selectionLabels) || comparableContainsAny(label, selectionLabels)) && lineMatches(label)) return true;
  const normalizedSelection = loose(target.selection || "");
  if ((normalizedSelection.includes("under") || normalizedSelection.includes("小于")) && /\bunder\b|小于|小\s*\d|低于/.test(loose(label)) && lineMatches(label)) return true;
  if ((normalizedSelection.includes("over") || normalizedSelection.includes("大于")) && /\bover\b|大于|大\s*\d|高于/.test(loose(label)) && lineMatches(label)) return true;
  return false;
};
const bestContext = (button, outcomeOK) => {
  let best = null;
  let node = button;
  for (let depth = 0; node && depth < 9; depth += 1, node = node.parentElement) {
    const text = elementText(node);
    if (!text || text.length > 6500) continue;
    if (!containsAny(text, marketLabels)) continue;
    if (!familyTextOK(text)) continue;
    if (forbiddenMarketText(text)) continue;
    if (!outcomeOK && !containsAny(text, selectionLabels) && !comparableContainsAny(text, selectionLabels)) continue;
    if (!outcomeOK && !lineMatches(text)) continue;
    if (scopeLabels.length && !containsAny(text, scopeLabels) && !containsAny(text, marketLabels)) continue;
    if (!best || text.length < best.text.length) best = {node, text, depth};
  }
  return best;
};
	const clickExpanders = () => {
	  const labels = ["load more", "加载更多", "更多", "显示更多", "show more"];
	  const clicked = [];
  for (const button of Array.from(document.querySelectorAll("button"))) {
    const text = elementText(button);
    if (!text || !textHasAny(text, labels)) continue;
    if (button.disabled || button.getAttribute("aria-disabled") === "true") continue;
    try {
      const scroll = scrollElementIntoView(button);
      pointerClick(button);
      const rect = button.getBoundingClientRect();
      clicked.push({text, y: Math.round(rect.y), scroll});
      if (clicked.length >= 3) break;
    } catch (_) {}
	  }
	  return clicked;
	};
	const clickMarketHeaders = () => {
	  const clicked = [];
	  const controls = Array.from(document.querySelectorAll("button, summary, [role='button']"));
	  for (const control of controls) {
	    if (clicked.length >= 4) break;
	    if (control.disabled || control.getAttribute("aria-disabled") === "true") continue;
	    const text = normalize(elementText(control) + " " + elementMeta(control));
	    if (!text || text.length > 900) continue;
	    const mentionsMarket = containsAny(text, marketLabels);
	    const mentionsScope = !scopeLabels.length || containsAny(text, scopeLabels);
	    if (!mentionsMarket || !mentionsScope || !familyTextOK(text) || forbiddenMarketText(text)) continue;
	    try {
	      scrollElementIntoView(control);
	      pointerClick(control);
	      clicked.push(text.slice(0, 180));
	    } catch (_) {}
	  }
	  return clicked;
	};
const candidates = [];
for (const button of Array.from(document.querySelectorAll("button"))) {
  const buttonText = elementText(button);
  if (!buttonText) continue;
  const buttonTargetOK = buttonMatchesSelection(button);
  const ctx = bestContext(button, buttonTargetOK);
  if (!ctx) continue;
  const merged = normalize(buttonText + " " + elementMeta(button) + " " + ctx.text);
  if (!buttonTargetOK && !oddsMatch(buttonText)) continue;
  if (!containsAny(ctx.text, marketLabels)) continue;
  if (!familyTextOK(ctx.text)) continue;
  if (forbiddenMarketText(ctx.text)) continue;
  if (!buttonTargetOK && !lineMatches(merged)) continue;
  if (!buttonTargetOK && !containsAny(merged, selectionLabels) && !comparableContainsAny(merged, selectionLabels)) continue;
  const oddsOK = oddsMatch(buttonText);
  let score = 0;
  if (buttonTargetOK) score += 30;
  if (buttonAria(button)) score += 10;
  if (containsAny(elementMeta(button), selectionLabels)) score += 8;
  if (oddsOK) score += 4;
  candidates.push({button, buttonText, ctx: ctx.text, depth: ctx.depth, score, oddsOK, buttonTargetOK});
}
candidates.sort((a, b) => b.score - a.score || a.depth - b.depth || a.ctx.length - b.ctx.length);
	if (!candidates.length) {
	  window.__scanStakeClickAttempt = Number(window.__scanStakeClickAttempt || 0) + 1;
	  const expandedMarkets = clickMarketHeaders();
	  const expanded = clickExpanders();
	  let searchScroll = null;
	  try {
	    const root = primaryScrollRoot();
	    if (root) {
	      const step = Math.max(520, Math.floor(root.clientHeight * 0.78));
	      root.scrollTop = Math.min(root.scrollHeight - root.clientHeight, Math.max(0, root.scrollTop + step));
	      root.dispatchEvent(new Event("scroll", {bubbles: true}));
	      searchScroll = {root: true, scroll_top: Math.round(root.scrollTop), scroll_height: root.scrollHeight};
	    } else {
	      const top = Math.min(document.body.scrollHeight || 0, window.__scanStakeClickAttempt * 520);
	      window.scrollTo({top, behavior: "auto"});
	      searchScroll = {root: false, top};
	    }
  } catch (_) {}
	  return JSON.stringify({
	    ok: false,
	    error: expandedMarkets.length ? "expanded_market" : (expanded.length ? "expanded_more" : "not_found"),
	    scope_tab: scopeTab,
	    expanded_markets: expandedMarkets,
	    expanded_more: expanded,
	    search_scroll: searchScroll,
	    candidates: 0,
    context_text: normalize(Array.from(document.querySelectorAll("button")).slice(0, 80).map((button) => elementText(button)).join(" || ")).slice(0, 1200)
  });
}
const picked = candidates[0];
window.__scanStakeHadSlipBefore = hasExistingSlipItem();
const pickedScroll = scrollElementIntoView(picked.button);
const rect = picked.button.getBoundingClientRect();
const viewport = {
  x: rect.left + rect.width / 2,
  y: rect.top + rect.height / 2,
};
const point = {
  x: window.screenX + Math.max(0, (window.outerWidth - window.innerWidth) / 2) + viewport.x,
  y: window.screenY + Math.max(0, window.outerHeight - window.innerHeight) + viewport.y,
};
window.__scanStakeClickPoint = point;
window.__scanStakeClickViewportPoint = viewport;
pointerClick(picked.button);
return JSON.stringify({
  ok: true,
  candidates: candidates.length,
  button_text: picked.buttonText,
  odds_matched: picked.oddsOK,
  selection_matched: picked.buttonTargetOK,
  click_x: Math.round(point.x),
  click_y: Math.round(point.y),
  viewport_x: Math.round(viewport.x),
  viewport_y: Math.round(viewport.y),
  scroll: pickedScroll,
  scope_tab: scopeTab,
  context_text: picked.ctx.slice(0, 700)
});
})()`, string(body)), nil
}

func stakeVerifyJavaScript(target StakeBetSlipTarget) (string, error) {
	body, err := json.Marshal(target)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`(() => {
	const target = %s;
	const normalize = (value) => String(value || "").replace(/\s+/g, " ").trim();
	const loose = (value) => normalize(value).toLowerCase();
const contains = (haystack, needle) => !needle || loose(haystack).includes(loose(needle));
const containsAny = (haystack, values) => {
  const list = (values || []).map(normalize).filter(Boolean);
  if (!list.length) return true;
  return list.some((value) => contains(haystack, value));
};
const oddsMatch = (text) => {
  const odds = Number(target.odds || 0);
  if (!(odds > 1)) return true;
  const values = (text.match(/\d+(?:\.\d+)?/g) || []).map(Number);
  return values.some((value) => Math.abs(value - odds) <= 0.08);
};
const body = normalize(document.body.innerText || "");
const slipIndex = Math.max(body.lastIndexOf("投注单"), body.lastIndexOf("Bet Slip"), body.lastIndexOf("单注"));
const slipText = slipIndex >= 0 ? body.slice(slipIndex, slipIndex + 1200) : body.slice(-1200);
const exactStoreOK = (() => {
  const outcomeId = normalize(target.outcome_uuid || "");
  if (!outcomeId) return false;
  const eventId = normalize(target.provider_match_id || "");
  const provider = normalize(target.fixture_provider || "");
  let stored = [];
  try { stored = JSON.parse(sessionStorage.getItem("betPrePlacementStore") || "[]"); } catch (_) {}
  return stored.some((item) => {
    if (!item || normalize(item.outcomeId || item.id) !== outcomeId) return false;
    if (eventId && normalize(item.eventId) !== eventId) return false;
    if (provider && normalize(item.provider) !== provider) return false;
    return true;
  });
})();
const marketLabels = [target.market].concat(target.market_aliases || []);
const selectionLabels = [target.selection].concat(target.selection_aliases || []);
const marketKind = loose([target.market].concat(target.market_aliases || []).join(" "));
const marketFamily = loose(target.market_family || "");
const targetLineNumber = (() => {
  const lineFamilies = ["map_handicap", "kill_handicap", "total_maps", "total_rounds", "total_kills"];
  const lineSource = normalize(target.line_key || (lineFamilies.includes(marketFamily) ? target.selection : ""));
  const values = lineSource.match(/[+-]?\d+(?:\.\d+)?/g) || [];
  if (!values.length) return 0;
  const parsed = Number(values[values.length - 1]);
  return Number.isFinite(parsed) ? Math.abs(parsed) : 0;
})();
const lineMatches = (text) => {
  if (!(targetLineNumber > 0)) return true;
  const values = (String(text || "").match(/[+-]?\d+(?:\.\d+)?/g) || []).map(Number);
  return values.some((value) => Number.isFinite(value) && Math.abs(Math.abs(value) - targetLineNumber) <= 0.001);
};
const textHasAny = (text, terms) => terms.some((term) => loose(text).includes(loose(term)));
const forbiddenMarketText = (text) => {
  const value = loose(text);
  if (marketFamily === "map_handicap") return textHasAny(value, ["击杀", "kill", "kills", "kill handicap", "比赛击杀", "总击杀", "回合让分", "round handicap"]);
  if (marketFamily === "kill_handicap") return textHasAny(value, ["地图让分", "map handicap"]) && !textHasAny(value, ["击杀", "kill"]);
  if (marketFamily === "total_maps") return textHasAny(value, ["击杀", "kill", "round", "回合", "比分", "score", "让分", "handicap"]);
  if (marketFamily === "total_rounds") return textHasAny(value, ["击杀", "kill", "地图总数", "total maps", "比分", "score", "让分", "handicap"]);
  if (marketFamily === "map_winner") return textHasAny(value, ["手枪", "pistol", "first blood", "1st blood", "一血", "首杀", "baron", "dragon", "tower", "男爵", "大龙", "小龙", "防御塔", "让分", "handicap", "总数", "total", "比分", "score"]);
  if (marketFamily === "match_winner") return textHasAny(value, ["手枪", "pistol", "first blood", "1st blood", "一血", "首杀", "baron", "dragon", "tower", "男爵", "大龙", "小龙", "防御塔", "让分", "handicap", "总数", "total", "比分", "score"]);
  return false;
};
const familyTextOK = (text) => {
  if (!marketFamily || marketFamily === "unknown") return true;
  switch (marketFamily) {
    case "map_handicap": return textHasAny(text, ["handicap", "让分"]) && !textHasAny(text, ["kill", "击杀"]);
    case "kill_handicap": return textHasAny(text, ["kill handicap", "击杀让分", "比赛击杀"]);
    case "total_maps": return textHasAny(text, ["total maps", "地图总数", "总地图", "比赛地图数"]);
    case "total_rounds": return textHasAny(text, ["total rounds", "回合总数", "总回合"]);
    case "total_kills": return textHasAny(text, ["total kills", "击杀总数", "总击杀"]);
    case "correct_score": return textHasAny(text, ["correct score", "correct map score", "正确比分", "正确地图比分"]);
    case "pistol_winner": return textHasAny(text, ["pistol", "手枪"]);
    case "first_blood": return textHasAny(text, ["blood", "一血", "首杀", "首先击杀", "第一滴血"]);
    case "first_baron": return textHasAny(text, ["baron", "男爵", "大龙", "纳什"]);
    case "first_dragon": return textHasAny(text, ["dragon", "小龙", "飞龙"]);
    case "first_tower": return textHasAny(text, ["tower", "防御塔", "首塔"]);
    case "odd_even_kills": return textHasAny(text, ["odd/even", "odd even", "单双", "击杀数单双", "总击杀数单双", "总杀伤力", "total rounds", "回合数单双", "总回合数单双"]);
    case "map_winner": return textHasAny(text, ["winner", "获胜者"]) && !forbiddenMarketText(text);
    case "match_winner": return textHasAny(text, ["winner", "获胜者"]) && !forbiddenMarketText(text);
    default: return true;
  }
};
const comparable = (value) => loose(value).replace(/[()]/g, " ").replace(/\+/g, " ").replace(/\s+/g, " ").trim();
const comparableContainsAny = (haystack, values) => {
  const value = comparable(haystack);
  return (values || []).map(comparable).filter(Boolean).some((needle) => value.includes(needle));
};
const targetTextOK = (text) => containsAny(text, marketLabels) && familyTextOK(text) && (containsAny(text, selectionLabels) || comparableContainsAny(text, selectionLabels)) && lineMatches(text) && !forbiddenMarketText(text);
const visible = (element) => {
  const rect = element.getBoundingClientRect?.();
  const style = window.getComputedStyle ? window.getComputedStyle(element) : null;
  return rect && rect.width > 0 && rect.height > 0 && (!style || (style.display !== "none" && style.visibility !== "hidden"));
};
const hasAmountInput = Array.from(document.querySelectorAll("input, textarea, [contenteditable='true']")).some((input) => {
  const type = String(input.getAttribute("type") || "").toLowerCase();
  if (["checkbox", "radio", "submit", "button", "hidden", "range"].includes(type)) return false;
  if (input.disabled || input.readOnly) return false;
  if (!visible(input)) return false;
  const meta = normalize([
    input.getAttribute("placeholder"),
    input.getAttribute("aria-label"),
    input.getAttribute("name"),
    input.id,
    input.className,
    input.closest("form, section, aside, div")?.innerText,
  ].join(" "));
  return contains(meta, "投注单") || contains(meta, "Bet Slip") || contains(meta, "单注") || contains(meta, "支付额") || contains(meta, "amount") || contains(meta, "$") || contains(meta, "USDT") || contains(input.getAttribute("placeholder"), "0.00");
});
	const emptySlip = /投注单为空|bet slip is empty|empty/i.test(slipText);
	const hasSlipItem = !emptySlip && /单注|single|投注单\s*\d+/i.test(slipText);
	const fallbackOK = false;
	const textTargetOK = hasSlipItem && targetTextOK(slipText);
	const targetOK = (exactStoreOK && (hasSlipItem || hasAmountInput)) || textTargetOK;
	return JSON.stringify({ok: targetOK, exact_store_ok: exactStoreOK, odds_matched: exactStoreOK ? true : oddsMatch(slipText), fallback_ok: fallbackOK, has_slip_item: hasSlipItem, empty_betslip: emptySlip, has_amount_input: hasAmountInput, slip_text: slipText});
	})()`, string(body)), nil
}

func stakeFillAmountJavaScript(target StakeBetSlipTarget) (string, error) {
	body, err := json.Marshal(target)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`(() => {
const target = %s;
const amount = Number(target.bet_amount || 0);
if (!(amount > 0)) {
  return JSON.stringify({ok: true, skipped: true});
}
const normalize = (value) => String(value || "").replace(/\s+/g, " ").trim();
	const loose = (value) => normalize(value).toLowerCase();
const contains = (haystack, needle) => !needle || loose(haystack).includes(loose(needle));
const containsAny = (haystack, values) => {
  const list = (values || []).map(normalize).filter(Boolean);
  if (!list.length) return true;
  return list.some((value) => contains(haystack, value));
};
const oddsMatch = (text) => {
  const odds = Number(target.odds || 0);
  if (!(odds > 1)) return true;
  const values = (text.match(/\d+(?:\.\d+)?/g) || []).map(Number);
  return values.some((value) => Math.abs(value - odds) <= 0.08);
};
const body = normalize(document.body.innerText || "");
const slipIndex = Math.max(body.lastIndexOf("投注单"), body.lastIndexOf("Bet Slip"), body.lastIndexOf("单注"));
const slipText = slipIndex >= 0 ? body.slice(slipIndex, slipIndex + 1600) : body.slice(-1600);
const exactStoreOK = (() => {
  const outcomeId = normalize(target.outcome_uuid || "");
  if (!outcomeId) return false;
  const eventId = normalize(target.provider_match_id || "");
  const provider = normalize(target.fixture_provider || "");
  let stored = [];
  try { stored = JSON.parse(sessionStorage.getItem("betPrePlacementStore") || "[]"); } catch (_) {}
  return stored.some((item) => {
    if (!item || normalize(item.outcomeId || item.id) !== outcomeId) return false;
    if (eventId && normalize(item.eventId) !== eventId) return false;
    if (provider && normalize(item.provider) !== provider) return false;
    return true;
  });
})();
const marketLabels = [target.market].concat(target.market_aliases || []);
const selectionLabels = [target.selection].concat(target.selection_aliases || []);
const marketKind = loose([target.market].concat(target.market_aliases || []).join(" "));
const marketFamily = loose(target.market_family || "");
const targetLineNumber = (() => {
  const lineFamilies = ["map_handicap", "kill_handicap", "total_maps", "total_rounds", "total_kills"];
  const lineSource = normalize(target.line_key || (lineFamilies.includes(marketFamily) ? target.selection : ""));
  const values = lineSource.match(/[+-]?\d+(?:\.\d+)?/g) || [];
  if (!values.length) return 0;
  const parsed = Number(values[values.length - 1]);
  return Number.isFinite(parsed) ? Math.abs(parsed) : 0;
})();
const lineMatches = (text) => {
  if (!(targetLineNumber > 0)) return true;
  const values = (String(text || "").match(/[+-]?\d+(?:\.\d+)?/g) || []).map(Number);
  return values.some((value) => Number.isFinite(value) && Math.abs(Math.abs(value) - targetLineNumber) <= 0.001);
};
const textHasAny = (text, terms) => terms.some((term) => loose(text).includes(loose(term)));
const forbiddenMarketText = (text) => {
  const value = loose(text);
  if (marketFamily === "map_handicap") return textHasAny(value, ["击杀", "kill", "kills", "kill handicap", "比赛击杀", "总击杀", "回合让分", "round handicap"]);
  if (marketFamily === "kill_handicap") return textHasAny(value, ["地图让分", "map handicap"]) && !textHasAny(value, ["击杀", "kill"]);
  if (marketFamily === "total_maps") return textHasAny(value, ["击杀", "kill", "round", "回合", "比分", "score", "让分", "handicap"]);
  if (marketFamily === "total_rounds") return textHasAny(value, ["击杀", "kill", "地图总数", "total maps", "比分", "score", "让分", "handicap"]);
  if (marketFamily === "map_winner") return textHasAny(value, ["手枪", "pistol", "first blood", "1st blood", "一血", "首杀", "baron", "dragon", "tower", "男爵", "大龙", "小龙", "防御塔", "让分", "handicap", "总数", "total", "比分", "score"]);
  if (marketFamily === "match_winner") return textHasAny(value, ["手枪", "pistol", "first blood", "1st blood", "一血", "首杀", "baron", "dragon", "tower", "男爵", "大龙", "小龙", "防御塔", "让分", "handicap", "总数", "total", "比分", "score"]);
  return false;
};
const familyTextOK = (text) => {
  if (!marketFamily || marketFamily === "unknown") return true;
  switch (marketFamily) {
    case "map_handicap": return textHasAny(text, ["handicap", "让分"]) && !textHasAny(text, ["kill", "击杀"]);
    case "kill_handicap": return textHasAny(text, ["kill handicap", "击杀让分", "比赛击杀"]);
    case "total_maps": return textHasAny(text, ["total maps", "地图总数", "总地图", "比赛地图数"]);
    case "total_rounds": return textHasAny(text, ["total rounds", "回合总数", "总回合"]);
    case "total_kills": return textHasAny(text, ["total kills", "击杀总数", "总击杀"]);
    case "correct_score": return textHasAny(text, ["correct score", "correct map score", "正确比分", "正确地图比分"]);
    case "pistol_winner": return textHasAny(text, ["pistol", "手枪"]);
    case "first_blood": return textHasAny(text, ["blood", "一血", "首杀", "首先击杀", "第一滴血"]);
    case "first_baron": return textHasAny(text, ["baron", "男爵", "大龙", "纳什"]);
    case "first_dragon": return textHasAny(text, ["dragon", "小龙", "飞龙"]);
    case "first_tower": return textHasAny(text, ["tower", "防御塔", "首塔"]);
    case "odd_even_kills": return textHasAny(text, ["odd/even", "odd even", "单双", "击杀数单双", "总击杀数单双", "总杀伤力", "total rounds", "回合数单双", "总回合数单双"]);
    case "map_winner": return textHasAny(text, ["winner", "获胜者"]) && !forbiddenMarketText(text);
    case "match_winner": return textHasAny(text, ["winner", "获胜者"]) && !forbiddenMarketText(text);
    default: return true;
  }
};
const comparable = (value) => loose(value).replace(/[()]/g, " ").replace(/\+/g, " ").replace(/\s+/g, " ").trim();
const comparableContainsAny = (haystack, values) => {
  const value = comparable(haystack);
  return (values || []).map(comparable).filter(Boolean).some((needle) => value.includes(needle));
};
	const emptySlip = /投注单为空|bet slip is empty|empty/i.test(slipText);
	const hasSlipItem = !emptySlip && /单注|single|投注单\s*\d+/i.test(slipText);
	const textTargetOK = hasSlipItem && containsAny(slipText, marketLabels) && familyTextOK(slipText) && (containsAny(slipText, selectionLabels) || comparableContainsAny(slipText, selectionLabels)) && lineMatches(slipText) && !forbiddenMarketText(slipText);
	const slipHasTarget = exactStoreOK || textTargetOK;
	if (!slipHasTarget) {
	  return JSON.stringify({ok: false, error: emptySlip ? "empty_betslip" : "target_not_verified", exact_store_ok: exactStoreOK, amount});
	}
const visible = (element) => {
  const rect = element.getBoundingClientRect?.();
  const style = window.getComputedStyle ? window.getComputedStyle(element) : null;
  return rect && rect.width > 0 && rect.height > 0 && (!style || (style.display !== "none" && style.visibility !== "hidden"));
};
const scoreInput = (element) => {
  const context = normalize(element.closest("form, section, aside, div")?.innerText || "");
  const meta = normalize([
    element.getAttribute("placeholder"),
    element.getAttribute("aria-label"),
    element.getAttribute("name"),
    element.id,
    element.className,
    context,
  ].join(" "));
  let score = 0;
  if (contains(meta, "投注单") || contains(meta, "Bet Slip") || contains(meta, "单注")) score += 8;
  if (contains(meta, "支付额") || contains(meta, "Total Stake") || contains(meta, "金额") || contains(meta, "amount")) score += 4;
  if (contains(meta, "$") || contains(meta, "USDT") || contains(meta, "USD")) score += 2;
  return score;
};
const candidates = Array.from(document.querySelectorAll("input, textarea, [contenteditable='true']"))
  .filter((input) => {
    const type = String(input.getAttribute("type") || "").toLowerCase();
    if (["checkbox", "radio", "submit", "button", "hidden"].includes(type)) return false;
    if (input.disabled || input.readOnly) return false;
    return visible(input);
  })
  .map((input) => ({input, score: scoreInput(input)}))
  .filter((item) => item.score > 0)
  .sort((a, b) => b.score - a.score);
if (!candidates.length) {
  return JSON.stringify({ok: false, error: "amount_input_not_found", amount});
}
const input = candidates[0].input;
const amountText = amount.toFixed(2).replace(/\.00$/, "").replace(/(\.\d)0$/, "$1");
input.scrollIntoView({block: "center", inline: "center"});
input.focus();
input.click();
if ("value" in input) {
  const proto = Object.getPrototypeOf(input);
  const descriptor = Object.getOwnPropertyDescriptor(proto, "value") || Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value");
  if (descriptor && descriptor.set) {
    descriptor.set.call(input, amountText);
  } else {
    input.value = amountText;
  }
} else {
  input.textContent = amountText;
}
input.dispatchEvent(new InputEvent("input", {bubbles: true, inputType: "insertText", data: amountText}));
input.dispatchEvent(new Event("change", {bubbles: true}));
input.dispatchEvent(new KeyboardEvent("keyup", {bubbles: true, key: "0"}));
const inputValue = "value" in input ? input.value : input.textContent;
const parsed = Number(String(inputValue || "").replace(/,/g, "").replace(/[^\d.]/g, ""));
const ok = Number.isFinite(parsed) && Math.abs(parsed - amount) <= 0.01;
return JSON.stringify({ok, error: ok ? "" : "amount_value_mismatch", amount, input_value: inputValue || ""});
})()`, string(body)), nil
}
