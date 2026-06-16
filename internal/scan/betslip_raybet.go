package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const raybetBetSlipTimeout = 25 * time.Second

func (a *App) OpenRaybetBetSlip(ctx context.Context, req RaybetBetSlipOpenRequest) (RaybetBetSlipOpenResult, error) {
	req.ProviderMatchID = strings.TrimSpace(req.ProviderMatchID)
	req.RuntimeRef = strings.TrimSpace(req.RuntimeRef)
	if req.BetAmount < 0 {
		req.BetAmount = 0
	}
	if req.ProviderMatchID == "" || req.RuntimeRef == "" {
		return RaybetBetSlipOpenResult{}, errors.New("missing raybet match id or odds id")
	}
	if err := validateRaybetBetSlipRequest(req); err != nil {
		return RaybetBetSlipOpenResult{}, err
	}
	market, ok, err := a.store.RawMarket("raybet", req.ProviderMatchID, req.RuntimeRef)
	if err != nil {
		return RaybetBetSlipOpenResult{}, err
	}
	if !ok {
		return RaybetBetSlipOpenResult{}, errors.New("raybet market not found")
	}
	liveApplied := false
	if live, err := a.store.LiveMarkets(); err == nil {
		if current, exists := live[liveMarketKey("raybet", req.ProviderMatchID, req.RuntimeRef)]; exists {
			market.Odds = current.Odds
			market.Available = current.Available
			market.Status = current.Status
			market.LastUpdate = current.LastUpdate
			market.UpdatedAt = current.UpdatedAt
			liveApplied = true
		}
	}
	if req.Odds > 1 && !liveApplied {
		market.Odds = req.Odds
	}
	target := raybetBetSlipTargetFromMarket(market)
	target.BetAmount = req.BetAmount
	matchURL := a.raybetMatchURL(req.ProviderMatchID, req.RuntimeRef)
	result := RaybetBetSlipOpenResult{
		URL:             matchURL,
		ProviderMatchID: req.ProviderMatchID,
		RuntimeRef:      req.RuntimeRef,
		Target:          target,
	}
	if err := validateRaybetMatchURL(matchURL, a.raybetOrigin()); err != nil {
		result.Message = "Raybet 比赛页 URL 不合法"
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
		out, err = runRaybetBetSlipChromeCDP(ctx, a.cfg.ChromeCDPURL, matchURL, target)
		result.RawOutput = out
		if err != nil {
			if openErr := openExternalURL(ctx, matchURL); openErr != nil {
				result.Message = "Raybet CDP 自动点击失败：" + err.Error() + "；并且打开官网页失败：" + openErr.Error()
				return result, nil
			}
			result.FallbackOpened = true
			result.Message = "已打开 Raybet 比赛页；CDP 自动点击失败：" + err.Error() + "。请先用 --remote-debugging-port=9222 启动 Chrome"
			return result, nil
		}
	} else if driver == betSlipDriverAppleScript {
		if runtime.GOOS != "darwin" {
			result.UnsupportedOS = runtime.GOOS
			if openErr := openExternalURL(ctx, matchURL); openErr != nil {
				result.Message = "当前系统不支持 AppleScript，且打开 Raybet 官网页失败：" + openErr.Error()
				return result, nil
			}
			result.FallbackOpened = true
			result.Message = "已打开 Raybet 比赛页；AppleScript 驱动只能在 macOS 使用"
			return result, nil
		}
		out, err = runRaybetBetSlipAppleScript(ctx, matchURL, target)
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
		Click  RaybetBetSlipClick  `json:"click"`
		Verify RaybetBetSlipVerify `json:"verify"`
		Fill   RaybetBetSlipFill   `json:"fill"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		result.Message = "raybet automation returned invalid response"
		return result, err
	}
	result.Click = envelope.Click
	result.Verify = envelope.Verify
	result.Fill = envelope.Fill
	if envelope.Click.OK && envelope.Click.OddsChanged && envelope.Click.CurrentOdds > 1 {
		market.Odds = envelope.Click.CurrentOdds
		market.Available = true
		if strings.TrimSpace(market.Status) == "" {
			market.Status = "1"
		}
		market.LastUpdate = fmt.Sprintf("betslip:%d", time.Now().UnixMilli())
		a.handleLiveMarket(market)
		result.Verify = RaybetBetSlipVerify{}
		result.Fill = RaybetBetSlipFill{Skipped: true}
		result.OK = true
		result.Message = fmt.Sprintf("Raybet 官网赔率已变化：%.3f -> %.3f，已打开盘口并同步赔率，本次未自动填金额", envelope.Click.PreviousOdds, envelope.Click.CurrentOdds)
		return result, nil
	}
	fillRequired := req.BetAmount > 0
	result.OK = envelope.Click.OK && envelope.Verify.OK && (!fillRequired || envelope.Fill.OK)
	if result.OK && fillRequired {
		result.Message = "Raybet 投注单已打开并填入金额"
	} else if result.OK {
		result.Message = "Raybet 投注单已打开并命中目标盘口"
	} else if !envelope.Click.OK {
		result.Message = "Raybet 页面未找到目标盘口"
	} else if !envelope.Verify.OK {
		result.Message = "Raybet 已点击目标盘口，但未能确认投注单内容"
	} else if fillRequired && !envelope.Fill.OK {
		result.Message = "Raybet 已命中目标盘口，但金额未能自动填入"
	} else {
		result.Message = "Raybet 投注单打开失败"
	}
	return result, nil
}

func (a *App) raybetOrigin() string {
	origin := strings.TrimRight(a.cfg.RaybetOrigin, "/")
	if origin == "" {
		return "https://www.ray003.com"
	}
	return origin
}

func (a *App) raybetMatchURL(matchID, oddsID string) string {
	origin := a.raybetOrigin()
	u, err := url.Parse(origin + "/match/" + url.PathEscape(matchID))
	if err != nil {
		return origin + "/match/" + matchID
	}
	q := u.Query()
	q.Set("odds_id", oddsID)
	u.RawQuery = q.Encode()
	return u.String()
}

func raybetBetSlipTargetFromMarket(market RawMarket) RaybetBetSlipTarget {
	parts := splitDisplayMarket(market.DisplayMarket)
	scopeKey := strings.TrimSpace(market.ScopeInstanceKey)
	if scopeKey == "" && len(parts) > 0 {
		scopeKey = strings.TrimSpace(parts[0])
	}
	target := RaybetBetSlipTarget{
		RuntimeRef:   strings.TrimSpace(market.RuntimeRef),
		ScopeKey:     scopeKey,
		ScopeLabel:   raybetScopeLabel(scopeKey),
		ScopeAliases: raybetScopeAliases(scopeKey),
		LineKey:      strings.TrimSpace(market.LineKey),
		MarketFamily: betSlipMarketFamily(market),
		Odds:         market.Odds,
	}
	if len(parts) > 1 {
		target.Market = strings.TrimSpace(parts[1])
	}
	if len(parts) > 2 {
		target.Selection = strings.TrimSpace(strings.Join(parts[2:], " / "))
	}
	if target.Market == "" {
		target.Market = strings.TrimSpace(market.StandardLabel)
		if idx := strings.Index(target.Market, " / "); idx >= 0 {
			target.Market = strings.TrimSpace(target.Market[:idx])
		}
	}
	if target.Selection == "" {
		target.Selection = strings.TrimSpace(market.OptionProviderTeamName)
	}
	if target.LineKey == "" {
		if line := raybetLinePattern.FindString(target.Selection); line != "" {
			target.LineKey = line
		} else if line := raybetLinePattern.FindString(market.DisplayMarket); line != "" {
			target.LineKey = line
		}
	}
	target.MarketAliases = raybetMarketAliases(target.Market, market.RawMarketSignature)
	target.SelectionAliases = raybetSelectionAliases(target.Selection)
	target.SelectionAliases = appendRaybetTeamSelectionAliases(target.SelectionAliases, target.Selection, market.OptionProviderTeamName, market.OptionStandardTeamName)
	return target
}

func splitDisplayMarket(value string) []string {
	raw := strings.Split(value, " / ")
	out := make([]string, 0, len(raw))
	for _, part := range raw {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func raybetScopeLabel(scope string) string {
	normalized := strings.ToLower(strings.TrimSpace(scope))
	if normalized == "" || normalized == "none" {
		return ""
	}
	switch normalized {
	case "series", "final", "match", "all":
		return "全场"
	}
	if strings.HasPrefix(normalized, "map") {
		digits := strings.TrimLeft(strings.TrimPrefix(normalized, "map"), "_- ")
		if digits != "" {
			if n, err := strconv.Atoi(digits); err == nil && n > 0 {
				return fmt.Sprintf("地图%d", n)
			}
		}
	}
	return scope
}

func raybetScopeAliases(scope string) []string {
	label := raybetScopeLabel(scope)
	normalized := strings.ToLower(strings.TrimSpace(scope))
	aliases := uniqueStrings(label)
	if strings.HasPrefix(normalized, "map") {
		digits := strings.TrimLeft(strings.TrimPrefix(normalized, "map"), "_- ")
		if digits != "" {
			if n, err := strconv.Atoi(digits); err == nil && n > 0 {
				aliases = appendUnique(aliases, fmt.Sprintf("Map %d", n))
				aliases = appendUnique(aliases, fmt.Sprintf("Map%d", n))
				aliases = appendUnique(aliases, fmt.Sprintf("R%d", n))
				aliases = appendUnique(aliases, fmt.Sprintf("Round %d", n))
				aliases = appendUnique(aliases, fmt.Sprintf("第%d局", n))
				aliases = appendUnique(aliases, fmt.Sprintf("第 %d 局", n))
				aliases = appendUnique(aliases, fmt.Sprintf("第%d图", n))
				aliases = appendUnique(aliases, fmt.Sprintf("第 %d 图", n))
			}
		}
	}
	switch normalized {
	case "series", "final", "match", "all":
		aliases = appendUnique(aliases, "Full Match", "All", "Match", "Full Time")
	}
	return aliases
}

func raybetMarketAliases(market, signature string) []string {
	aliases := uniqueStrings(market)
	if signature != "" {
		parts := strings.Split(signature, "|")
		for i := len(parts) - 1; i >= 0; i-- {
			part := strings.TrimSpace(parts[i])
			if part == "" {
				continue
			}
			if strings.ContainsAny(part, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz") && len(part) > 3 {
				aliases = appendUnique(aliases, part)
				break
			}
		}
	}
	switch strings.TrimSpace(market) {
	case "获胜者":
		aliases = appendUnique(aliases, "Winner", "Match Winner")
	case "地图让分":
		aliases = appendUnique(aliases, "Match Handicap", "Map Handicap", "Maps Handicap")
	case "地图总数":
		aliases = appendUnique(aliases, "Total Maps")
	case "正确地图比分":
		aliases = appendUnique(aliases, "Correct Map Score", "Correct Score")
	case "第一手枪局获胜者":
		aliases = appendUnique(aliases, "1st Pistol Round - Winner", "Pistol Round 1 Winner")
	case "第二手枪局获胜者":
		aliases = appendUnique(aliases, "2nd Pistol Round - Winner", "Pistol Round 2 Winner")
	}
	if strings.Contains(market, "一血") || strings.Contains(market, "首杀") {
		aliases = appendUnique(aliases, "Draw First Blood", "First Blood", "1st Blood")
	}
	if strings.Contains(market, "大龙") || strings.Contains(market, "男爵") || strings.Contains(market, "纳什") {
		aliases = appendUnique(aliases, "Slain the First Baron", "First Baron", "1st Baron")
	}
	if strings.Contains(market, "小龙") || strings.Contains(market, "飞龙") {
		aliases = appendUnique(aliases, "Slain the First Dragon", "First Dragon", "1st Dragon")
	}
	if strings.Contains(market, "防御塔") || strings.Contains(market, "首塔") || strings.Contains(market, "座塔") {
		aliases = appendUnique(aliases, "Destroyed First Tower", "First Tower", "1st Tower")
	}
	if strings.Contains(market, "单双") {
		aliases = appendUnique(aliases, "Odd/Even", "Odd Even")
		if strings.Contains(market, "杀敌") || strings.Contains(market, "击杀") {
			aliases = appendUnique(aliases, "Total Kills Odd/Even", "Kills Odd/Even")
		}
		if strings.Contains(market, "回合") {
			aliases = appendUnique(aliases, "Total Rounds Odd/Even", "Rounds Odd/Even")
		}
	}
	return aliases
}

func raybetSelectionAliases(selection string) []string {
	selection = strings.TrimSpace(selection)
	aliases := uniqueStrings(selection)
	if selection == "" {
		return aliases
	}
	if strings.Contains(selection, "让分") {
		aliases = appendUnique(aliases, compactSpaces(strings.ReplaceAll(selection, "让分", " ")))
		aliases = appendUnique(aliases, compactSpaces(strings.ReplaceAll(selection, "让分", " Handicap ")))
	}
	if strings.Contains(selection, "大于") || strings.Contains(selection, ">") {
		value := selection
		value = strings.ReplaceAll(value, "大于>", "Over ")
		value = strings.ReplaceAll(value, "大于", "Over ")
		value = strings.ReplaceAll(value, ">", " ")
		aliases = appendUnique(aliases, compactSpaces(value))
	}
	if strings.Contains(selection, "小于") || strings.Contains(selection, "<") {
		value := selection
		value = strings.ReplaceAll(value, "小于<", "Under ")
		value = strings.ReplaceAll(value, "小于", "Under ")
		value = strings.ReplaceAll(value, "<", " ")
		aliases = appendUnique(aliases, compactSpaces(value))
	}
	switch selection {
	case "是":
		aliases = appendUnique(aliases, "Yes")
	case "否":
		aliases = appendUnique(aliases, "No")
	}
	lower := strings.ToLower(selection)
	if strings.Contains(selection, "比分为单") || strings.Contains(selection, "为单") || strings.Contains(selection, "奇") || lower == "odd" {
		aliases = appendUnique(aliases, "odd", "Odd", "单", "奇", "奇数")
	}
	if strings.Contains(selection, "比分为双") || strings.Contains(selection, "为双") || strings.Contains(selection, "偶") || lower == "even" {
		aliases = appendUnique(aliases, "even", "Even", "双", "偶", "偶数")
	}
	return aliases
}

var raybetLinePattern = regexp.MustCompile(`[+-]\d+(?:\.\d+)?`)

func appendRaybetTeamSelectionAliases(aliases []string, selection string, teamNames ...string) []string {
	line := raybetLinePattern.FindString(selection)
	for _, team := range teamNames {
		team = strings.TrimSpace(team)
		if team == "" {
			continue
		}
		aliases = appendUnique(aliases, team)
		if line != "" {
			aliases = appendUnique(
				aliases,
				team+" "+line,
				team+" ("+line+")",
				team+"让分"+line,
			)
		}
	}
	return aliases
}

func compactSpaces(value string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(value)), " ")
}

func appendUnique(values []string, items ...string) []string {
	seen := make(map[string]struct{}, len(values)+len(items))
	out := make([]string, 0, len(values)+len(items))
	for _, value := range values {
		key := strings.ToLower(strings.TrimSpace(value))
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, strings.TrimSpace(value))
	}
	for _, item := range items {
		key := strings.ToLower(strings.TrimSpace(item))
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, strings.TrimSpace(item))
	}
	return out
}

func uniqueStrings(items ...string) []string {
	return appendUnique(nil, items...)
}

func runRaybetBetSlipAppleScript(ctx context.Context, matchURL string, target RaybetBetSlipTarget) (string, error) {
	timeoutCtx, cancel := context.WithTimeout(ctx, raybetBetSlipTimeout)
	defer cancel()
	clickJS, err := raybetClickJavaScript(target)
	if err != nil {
		return "", err
	}
	verifyJS, err := raybetVerifyJavaScript(target)
	if err != nil {
		return "", err
	}
	fillJS, err := raybetFillAmountJavaScript(target)
	if err != nil {
		return "", err
	}
	script := fmt.Sprintf(`
tell application "Google Chrome"
	activate
	if (count of windows) = 0 then make new window
	set targetTab to make new tab at end of tabs of front window with properties {URL:%s}
	set active tab index of front window to (count of tabs of front window)
	repeat with i from 1 to 60
		if loading of targetTab is false then exit repeat
		delay 0.25
	end repeat
	repeat with i from 1 to 50
		tell targetTab to set oddsButtonCount to execute javascript "String(document.querySelectorAll('button.odds-button').length)"
		if oddsButtonCount is not "0" then exit repeat
		delay 0.4
	end repeat
	tell targetTab to set clickResult to execute javascript %s
	delay 1
	tell targetTab to set verifyResult to execute javascript %s
	tell targetTab to set fillResult to execute javascript %s
	return "{\"click\":" & clickResult & ",\"verify\":" & verifyResult & ",\"fill\":" & fillResult & "}"
end tell
`, appleScriptString(matchURL), appleScriptString(clickJS), appleScriptString(verifyJS), appleScriptString(fillJS))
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

func raybetReadyJavaScript(target RaybetBetSlipTarget) (string, error) {
	body, err := json.Marshal(target)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`(() => {
const target = %s;
const normalize = (value) => String(value || "").replace(/\s+/g, " ").trim();
const loose = (value) => normalize(value).toLowerCase();
const contains = (haystack, needle) => !needle || loose(haystack).includes(loose(needle));
const body = normalize(document.body.innerText || document.body.textContent || "");
const oddsButtons = document.querySelectorAll("button.odds-button").length;
const stageBlocks = document.querySelectorAll(".stage-list").length;
const labels = [target.market].concat(target.market_aliases || [], target.selection, target.selection_aliases || []).map(normalize).filter(Boolean);
const hasTargetText = labels.some((label) => contains(body, label));
return String(oddsButtons > 0 && stageBlocks > 0 && body.length > 600 && hasTargetText);
})()`, string(body)), nil
}

func raybetClickJavaScript(target RaybetBetSlipTarget) (string, error) {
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
const contextText = (button) => {
  const chunks = [];
  let node = button;
  for (let depth = 0; node && depth < 7; depth += 1, node = node.parentElement) {
    chunks.push(elementText(node));
  }
  return normalize(chunks.join(" "));
};
const oddsMatch = (text) => {
  const odds = Number(target.odds || 0);
  if (!(odds > 1)) return true;
  const values = (text.match(/\d+(?:\.\d+)?/g) || []).map(Number);
  return values.some((value) => Math.abs(value - odds) <= 0.005);
};
const runtimeRef = normalize(target.runtime_ref || "");
const marketFamily = loose(target.market_family || "");
const targetLineNumber = (() => {
  const values = normalize(target.line_key || "").match(/[+-]?\d+(?:\.\d+)?/g) || [];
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
const currentOddsFromText = (text) => {
  const values = (String(text || "").match(/[+-]?\d+(?:\.\d+)?/g) || []).map(Number).filter((value) => Number.isFinite(value) && value > 1);
  const oddsValues = needsExactLine ? values.filter((value) => Math.abs(Math.abs(value) - targetLineNumber) > 0.001) : values;
  if (!oddsValues.length) return 0;
  return oddsValues[0];
};
const textHasAny = (text, terms) => terms.some((term) => loose(text).includes(loose(term)));
const forbiddenMarketText = (text) => {
  const value = loose(text);
  if (marketFamily === "map_handicap") return textHasAny(value, ["击杀", "kill", "kills", "回合让分", "round handicap"]);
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
    case "total_maps": return textHasAny(text, ["total maps", "地图总数", "总地图"]);
    case "total_rounds": return textHasAny(text, ["total rounds", "回合总数", "总回合"]);
    case "total_kills": return textHasAny(text, ["total kills", "击杀总数", "总击杀"]);
    case "correct_score": return textHasAny(text, ["correct score", "correct map score", "正确比分", "正确地图比分"]);
    case "pistol_winner": return textHasAny(text, ["pistol", "手枪"]);
    case "odd_even_kills": return textHasAny(text, ["odd/even", "odd even", "单双", "total kills", "total rounds", "杀敌总数", "击杀总数", "总击杀", "回合总数", "总回合"]);
    case "first_blood": return textHasAny(text, ["first blood", "1st blood", "一血", "首杀", "第一滴血"]);
    case "first_baron": return textHasAny(text, ["baron", "男爵", "大龙", "纳什"]);
    case "first_dragon": return textHasAny(text, ["dragon", "小龙", "飞龙"]);
    case "first_tower": return textHasAny(text, ["tower", "防御塔", "首塔"]);
    case "map_winner": return textHasAny(text, ["winner", "获胜者"]) && !forbiddenMarketText(text);
    case "match_winner": return textHasAny(text, ["winner", "获胜者"]) && !forbiddenMarketText(text);
    default: return true;
  }
};
const nodeHasRuntimeRef = (node) => {
  if (!runtimeRef || !node) return false;
  const attrs = ["data-odds-id", "data-id", "data-key", "data-value", "id", "name", "value", "aria-label", "title"];
  for (const attr of attrs) {
    const value = node.getAttribute?.(attr);
    if (value && normalize(value).includes(runtimeRef)) return true;
  }
  const html = String(node.outerHTML || "");
  return html.length > 0 && html.length < 1800 && html.includes(runtimeRef);
};
const buttonHasRuntimeRef = (button) => {
  let node = button;
  for (let depth = 0; node && depth < 4; depth += 1, node = node.parentElement) {
    if (nodeHasRuntimeRef(node)) return true;
  }
  return false;
};
const marketLabels = [target.market].concat(target.market_aliases || []);
const scopeLabels = [target.scope_label].concat(target.scope_aliases || []);
const selectionLabels = [target.selection].concat(target.selection_aliases || []);
const oddEvenTarget = textHasAny([target.market].concat(target.market_aliases || [], target.selection, target.selection_aliases || []).join(" "), ["odd/even", "odd even", "单双", "比分为单", "比分为双"]);
const rawScope = loose(target.scope_key || "");
const fullScope = ["series", "final", "match", "all", ""].includes(rawScope);
const hasTargetScope = (text) => {
  if (fullScope) return containsAny(text, ["Full Match", "全场"]);
  return containsAny(text, scopeLabels);
};
	const scopeMarkers = [];
	for (let i = 1; i <= 5; i += 1) {
	  scopeMarkers.push("Map " + i, "Map" + i, "R" + i, "Round " + i, "第" + i + "局", "第 " + i + " 局", "第" + i + "图", "第 " + i + " 图");
	}
	const stageTitle = (stage) => {
	  const title = stage.querySelector(".stage-title");
	  if (title) return elementText(title);
	  const first = elementText(stage).slice(0, 120);
	  for (const marker of scopeMarkers) {
	    if (contains(first, marker)) return marker;
	  }
	  return "Full Match";
	};
	const stageMatches = (stage) => {
	  const title = stageTitle(stage);
	  if (containsAny(title, scopeLabels)) return true;
	  if (fullScope) {
	    return !containsAny(title, scopeMarkers);
	  }
	  return false;
	};
const marketSections = (stage) => Array.from(stage.querySelectorAll("section"))
  .filter((section) => {
    if (section.classList.contains("group-list") || section.classList.contains("odds-list") || section.classList.contains("stage-title")) return false;
    return section.querySelector("button.odds-button, button");
  });
const stageBlocks = Array.from(document.querySelectorAll(".stage-list"));
const matchedStages = stageBlocks.filter(stageMatches);
const searchRoots = matchedStages.length ? matchedStages : [document.body];
const optionText = (button) => {
  const chunks = [elementText(button)];
  let node = button.parentElement;
  for (let depth = 0; node && depth < 3; depth += 1, node = node.parentElement) {
    const buttons = Array.from(node.querySelectorAll("button.odds-button, button"));
    if (buttons.length > 1) break;
    chunks.push(elementText(node));
  }
  return normalize(chunks.join(" "));
};
const buttonContext = (button, fallbackText) => {
  let bestMarket = "";
  let bestFallback = "";
  let node = button;
  for (let depth = 0; node && depth < 7; depth += 1, node = node.parentElement) {
    const text = elementText(node);
    if (!text || text.length > 1100) continue;
    if (!oddsMatch(text) && !containsAny(text, selectionLabels)) continue;
    if (containsAny(text, marketLabels)) {
      if (!bestMarket || text.length < bestMarket.length) bestMarket = text;
      continue;
    }
    if (containsAny(text, scopeLabels) || containsAny(text, selectionLabels)) {
      if (!bestFallback || text.length < bestFallback.length) bestFallback = text;
    }
  }
  return bestMarket || bestFallback || normalize(String(fallbackText || "").slice(0, 1000));
};
const clickCandidate = (button) => {
  button.scrollIntoView({block: "center", inline: "center"});
  const rect = button.getBoundingClientRect();
  const point = {x: rect.left + rect.width / 2, y: rect.top + rect.height / 2};
  button.click();
  return {viewport_x: Math.round(point.x), viewport_y: Math.round(point.y)};
};
const candidates = [];
const selectionMatches = [];
for (const root of searchRoots) {
  const sections = marketSections(root);
  const scopedSections = sections.length ? sections : [root];
  for (const section of scopedSections) {
    const sectionText = elementText(section);
    if (!containsAny(sectionText, marketLabels)) continue;
    for (const button of Array.from(section.querySelectorAll("button.odds-button, button"))) {
      const buttonText = elementText(button);
      if (!buttonText) continue;
      const option = optionText(button);
      const localText = buttonContext(button, sectionText);
      const merged = normalize(stageTitle(root) + " " + option + " " + localText);
      const exactID = buttonHasRuntimeRef(button);
			const selectionInButton = containsAny(buttonText, selectionLabels);
			const selectionInOption = containsAny(option, selectionLabels);
			const selectionInSection = containsAny(localText, selectionLabels) || containsAny(sectionText, selectionLabels);
			const optionLineText = normalize(option + " " + buttonText);
			const buttonLineText = (buttonText.match(/[+-]?\d+(?:\.\d+)?/g) || []).length ? buttonText : optionLineText;
			if (!exactID && !hasTargetScope(merged)) continue;
			if (!exactID && oddEvenTarget && !selectionInButton) continue;
			if (!exactID && !selectionInOption && !(selectionInSection && oddsMatch(buttonText))) continue;
			if (!lineMatches(buttonLineText)) continue;
			if (!familyTextOK(merged) || forbiddenMarketText(merged)) continue;
			selectionMatches.push({
				button,
				buttonText,
        ctx: normalize(stageTitle(root) + " " + localText),
        currentOdds: currentOddsFromText(buttonText),
        selectionDirect: selectionInButton || selectionInOption
      });
      if (!exactID && !oddsMatch(buttonText)) continue;
      candidates.push({
        button,
        buttonText,
        ctx: normalize(stageTitle(root) + " " + localText),
        exactID,
        selectionDirect: selectionInButton || selectionInOption
      });
    }
  }
}
const exactCandidates = candidates.filter((item) => item.exactID);
if (exactCandidates.length === 1) {
  const picked = exactCandidates[0];
  const point = clickCandidate(picked.button);
  return JSON.stringify({
    ok: true,
    candidates: candidates.length,
    button_text: picked.buttonText,
    context_text: picked.ctx.slice(0, 600),
    exact_id: true,
    viewport_x: point.viewport_x,
    viewport_y: point.viewport_y
  });
}
if (!candidates.length) {
  const oddsChangedMatches = selectionMatches.filter((item) => item.currentOdds > 1 && (item.selectionDirect || selectionMatches.length === 1));
  if (oddsChangedMatches.length === 1) {
    const picked = oddsChangedMatches[0];
    const point = clickCandidate(picked.button);
    return JSON.stringify({
      ok: true,
      odds_changed: true,
      previous_odds: Number(target.odds || 0),
      current_odds: picked.currentOdds,
      candidates: 1,
      button_text: picked.buttonText,
      context_text: picked.ctx.slice(0, 600),
      viewport_x: point.viewport_x,
      viewport_y: point.viewport_y
    });
  }
  return JSON.stringify({
    ok: false,
    error: selectionMatches.length ? "odds_mismatch" : "not_found",
    candidates: 0,
    button_text: selectionMatches.map((item) => item.buttonText).slice(0, 6).join(" | "),
    context_text: normalize(searchRoots.map((root) => stageTitle(root) + " " + elementText(root).slice(0, 700)).join(" || ")).slice(0, 1200)
  });
}
const directCandidates = exactCandidates.length ? candidates : candidates.filter((item) => item.selectionDirect);
const resolvedCandidates = directCandidates.length ? directCandidates : candidates;
if (resolvedCandidates.length !== 1) {
  return JSON.stringify({
    ok: false,
    error: exactCandidates.length > 1 ? "ambiguous_exact_id" : "ambiguous",
    candidates: resolvedCandidates.length,
    raw_candidates: candidates.length,
    direct_candidates: directCandidates.length,
    button_text: resolvedCandidates.map((item) => item.buttonText).slice(0, 8).join(" | "),
    context_text: resolvedCandidates.map((item) => item.ctx).slice(0, 3).join(" || ").slice(0, 1200)
  });
}
const picked = resolvedCandidates[0];
const point = clickCandidate(picked.button);
return JSON.stringify({
  ok: true,
  candidates: resolvedCandidates.length,
  raw_candidates: candidates.length,
  direct_candidates: directCandidates.length,
  button_text: picked.buttonText,
  context_text: picked.ctx.slice(0, 600),
  viewport_x: point.viewport_x,
  viewport_y: point.viewport_y
});
})()`, string(body)), nil
}

func raybetVerifyJavaScript(target RaybetBetSlipTarget) (string, error) {
	body, err := json.Marshal(target)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`(() => {
const target = %s;
const normalize = (value) => String(value || "").replace(/\s+/g, " ").trim();
const contains = (haystack, needle) => !needle || normalize(haystack).toLowerCase().includes(normalize(needle).toLowerCase());
const containsAny = (haystack, values) => {
  const list = (values || []).map(normalize).filter(Boolean);
  if (!list.length) return true;
  return list.some((value) => contains(haystack, value));
};
const body = normalize(document.body.innerText || "");
const slipIndex = Math.max(body.lastIndexOf("投注单"), body.lastIndexOf("Bet Slip"));
const slipText = slipIndex >= 0 ? body.slice(slipIndex, slipIndex + 900) : body.slice(-900);
const rawLines = String(document.body.innerText || "").split(/\n+/).map(normalize).filter(Boolean);
const lineSlipIndex = rawLines.findIndex((line) => line === "投注单" || line === "Bet Slip" || line.includes("投注单") || line.includes("Bet Slip"));
const slipLines = lineSlipIndex >= 0 ? rawLines.slice(lineSlipIndex, lineSlipIndex + 40) : rawLines.slice(-40);
const selectionLabels = [target.selection].concat(target.selection_aliases || []);
const marketLabels = [target.market].concat(target.market_aliases || []);
const scopeLabels = [target.scope_label].concat(target.scope_aliases || []);
const rawScope = normalize(target.scope_key || "").toLowerCase();
const fullScope = ["series", "final", "match", "all", ""].includes(rawScope);
const marketFamily = normalize(target.market_family || "").toLowerCase();
const targetLineNumber = (() => {
  const values = normalize(target.line_key || "").match(/[+-]?\d+(?:\.\d+)?/g) || [];
  if (!values.length) return 0;
  const parsed = Number(values[values.length - 1]);
  return Number.isFinite(parsed) ? Math.abs(parsed) : 0;
})();
const odds = Number(target.odds || 0);
const lineHasOdds = (line) => {
  if (!(odds > 1)) return true;
  const values = (line.match(/\d+(?:\.\d+)?/g) || []).map(Number);
  return values.some((value) => Math.abs(value - odds) <= 0.005);
};
const loose = (value) => normalize(value).toLowerCase();
const textHasAny = (text, terms) => terms.some((term) => loose(text).includes(loose(term)));
const lineMatches = (text) => {
  if (!(targetLineNumber > 0)) return true;
  const values = (String(text || "").match(/[+-]?\d+(?:\.\d+)?/g) || []).map(Number);
  return values.some((value) => Number.isFinite(value) && Math.abs(Math.abs(value) - targetLineNumber) <= 0.001);
};
const forbiddenMarketText = (text) => {
  const value = loose(text);
  if (marketFamily === "map_handicap") return textHasAny(value, ["击杀", "kill", "kills", "回合让分", "round handicap"]);
  if (marketFamily === "kill_handicap") return textHasAny(value, ["地图让分", "map handicap"]) && !textHasAny(value, ["击杀", "kill"]);
  if (marketFamily === "total_maps") return textHasAny(value, ["击杀", "kill", "round", "回合", "比分", "score", "让分", "handicap"]);
  if (marketFamily === "total_rounds") return textHasAny(value, ["击杀", "kill", "地图总数", "total maps", "比分", "score", "让分", "handicap"]);
  return false;
};
const familyTextOK = (text) => {
  if (!marketFamily || marketFamily === "unknown") return true;
  switch (marketFamily) {
    case "map_handicap": return textHasAny(text, ["handicap", "让分"]) && !textHasAny(text, ["kill", "击杀"]);
    case "kill_handicap": return textHasAny(text, ["kill handicap", "击杀让分", "比赛击杀"]);
    case "total_maps": return textHasAny(text, ["total maps", "地图总数", "总地图"]);
    case "total_rounds": return textHasAny(text, ["total rounds", "回合总数", "总回合"]);
    case "total_kills": return textHasAny(text, ["total kills", "击杀总数", "总击杀"]);
    case "correct_score": return textHasAny(text, ["correct score", "correct map score", "正确比分", "正确地图比分"]);
    case "pistol_winner": return textHasAny(text, ["pistol", "手枪"]);
    case "odd_even_kills": return textHasAny(text, ["odd/even", "odd even", "单双", "total kills", "total rounds", "杀敌总数", "击杀总数", "总击杀", "回合总数", "总回合"]);
    case "first_blood": return textHasAny(text, ["first blood", "1st blood", "一血", "首杀", "第一滴血"]);
    case "first_baron": return textHasAny(text, ["baron", "男爵", "大龙", "纳什"]);
    case "first_dragon": return textHasAny(text, ["dragon", "小龙", "飞龙"]);
    case "first_tower": return textHasAny(text, ["tower", "防御塔", "首塔"]);
    case "map_winner": return textHasAny(text, ["winner", "获胜者"]) && !forbiddenMarketText(text);
    case "match_winner": return textHasAny(text, ["winner", "获胜者"]) && !forbiddenMarketText(text);
    default: return true;
  }
};
let matchedLine = "";
let matchedWindow = "";
for (let i = 0; i < slipLines.length; i += 1) {
  const line = slipLines[i];
  const windowText = normalize([slipLines[i - 1], line, slipLines[i + 1], slipLines[i + 2], slipLines[i + 3], slipLines[i + 4]].filter(Boolean).join(" "));
  if (!containsAny(windowText, marketLabels)) continue;
  if (!familyTextOK(windowText) || forbiddenMarketText(windowText)) continue;
  if (!containsAny(windowText, selectionLabels)) continue;
  if (!lineMatches(windowText)) continue;
  if (!lineHasOdds(windowText)) continue;
  const hasScope = fullScope ? containsAny(windowText, ["Full Match", "全场"]) : containsAny(windowText, scopeLabels);
  if (!hasScope) continue;
  matchedLine = line;
  matchedWindow = windowText;
  break;
}
return JSON.stringify({ok: Boolean(matchedLine), slip_text: slipText, matched_line: matchedLine, matched_window: matchedWindow});
})()`, string(body)), nil
}

func raybetFillAmountJavaScript(target RaybetBetSlipTarget) (string, error) {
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
const contains = (haystack, needle) => !needle || normalize(haystack).toLowerCase().includes(normalize(needle).toLowerCase());
const containsAny = (haystack, values) => {
  const list = (values || []).map(normalize).filter(Boolean);
  if (!list.length) return true;
  return list.some((value) => contains(haystack, value));
};
const rawLines = String(document.body.innerText || "").split(/\n+/).map(normalize).filter(Boolean);
const lineSlipIndex = rawLines.findIndex((line) => line === "投注单" || line === "Bet Slip" || line.includes("投注单") || line.includes("Bet Slip"));
const slipLines = lineSlipIndex >= 0 ? rawLines.slice(lineSlipIndex, lineSlipIndex + 40) : rawLines.slice(-40);
const selectionLabels = [target.selection].concat(target.selection_aliases || []);
const marketLabels = [target.market].concat(target.market_aliases || []);
const scopeLabels = [target.scope_label].concat(target.scope_aliases || []);
const rawScope = normalize(target.scope_key || "").toLowerCase();
const fullScope = ["series", "final", "match", "all", ""].includes(rawScope);
const marketFamily = normalize(target.market_family || "").toLowerCase();
const targetLineNumber = (() => {
  const values = normalize(target.line_key || "").match(/[+-]?\d+(?:\.\d+)?/g) || [];
  if (!values.length) return 0;
  const parsed = Number(values[values.length - 1]);
  return Number.isFinite(parsed) ? Math.abs(parsed) : 0;
})();
const odds = Number(target.odds || 0);
const windowHasOdds = (text) => {
  if (!(odds > 1)) return true;
  const values = (text.match(/\d+(?:\.\d+)?/g) || []).map(Number);
  return values.some((value) => Math.abs(value - odds) <= 0.005);
};
const loose = (value) => normalize(value).toLowerCase();
const textHasAny = (text, terms) => terms.some((term) => loose(text).includes(loose(term)));
const lineMatches = (text) => {
  if (!(targetLineNumber > 0)) return true;
  const values = (String(text || "").match(/[+-]?\d+(?:\.\d+)?/g) || []).map(Number);
  return values.some((value) => Number.isFinite(value) && Math.abs(Math.abs(value) - targetLineNumber) <= 0.001);
};
const forbiddenMarketText = (text) => {
  const value = loose(text);
  if (marketFamily === "map_handicap") return textHasAny(value, ["击杀", "kill", "kills", "回合让分", "round handicap"]);
  if (marketFamily === "kill_handicap") return textHasAny(value, ["地图让分", "map handicap"]) && !textHasAny(value, ["击杀", "kill"]);
  if (marketFamily === "total_maps") return textHasAny(value, ["击杀", "kill", "round", "回合", "比分", "score", "让分", "handicap"]);
  if (marketFamily === "total_rounds") return textHasAny(value, ["击杀", "kill", "地图总数", "total maps", "比分", "score", "让分", "handicap"]);
  return false;
};
const familyTextOK = (text) => {
  if (!marketFamily || marketFamily === "unknown") return true;
  switch (marketFamily) {
    case "map_handicap": return textHasAny(text, ["handicap", "让分"]) && !textHasAny(text, ["kill", "击杀"]);
    case "kill_handicap": return textHasAny(text, ["kill handicap", "击杀让分", "比赛击杀"]);
    case "total_maps": return textHasAny(text, ["total maps", "地图总数", "总地图"]);
    case "total_rounds": return textHasAny(text, ["total rounds", "回合总数", "总回合"]);
    case "total_kills": return textHasAny(text, ["total kills", "击杀总数", "总击杀"]);
    case "correct_score": return textHasAny(text, ["correct score", "correct map score", "正确比分", "正确地图比分"]);
    case "pistol_winner": return textHasAny(text, ["pistol", "手枪"]);
    case "odd_even_kills": return textHasAny(text, ["odd/even", "odd even", "单双", "total kills", "total rounds", "杀敌总数", "击杀总数", "总击杀", "回合总数", "总回合"]);
    case "first_blood": return textHasAny(text, ["first blood", "1st blood", "一血", "首杀", "第一滴血"]);
    case "first_baron": return textHasAny(text, ["baron", "男爵", "大龙", "纳什"]);
    case "first_dragon": return textHasAny(text, ["dragon", "小龙", "飞龙"]);
    case "first_tower": return textHasAny(text, ["tower", "防御塔", "首塔"]);
    case "map_winner": return textHasAny(text, ["winner", "获胜者"]) && !forbiddenMarketText(text);
    case "match_winner": return textHasAny(text, ["winner", "获胜者"]) && !forbiddenMarketText(text);
    default: return true;
  }
};
let matchedWindow = "";
for (let i = 0; i < slipLines.length; i += 1) {
  const windowText = normalize([slipLines[i - 1], slipLines[i], slipLines[i + 1], slipLines[i + 2], slipLines[i + 3], slipLines[i + 4]].filter(Boolean).join(" "));
  if (!containsAny(windowText, marketLabels)) continue;
  if (!familyTextOK(windowText) || forbiddenMarketText(windowText)) continue;
  if (!containsAny(windowText, selectionLabels)) continue;
  if (!lineMatches(windowText)) continue;
  if (!windowHasOdds(windowText)) continue;
  const hasScope = fullScope ? containsAny(windowText, ["Full Match", "全场"]) : containsAny(windowText, scopeLabels);
  if (!hasScope) continue;
  matchedWindow = windowText;
  break;
}
if (!matchedWindow) {
  return JSON.stringify({ok: false, error: "target_not_verified", amount});
}
const visible = (element) => {
  const rect = element.getBoundingClientRect?.();
  const style = window.getComputedStyle ? window.getComputedStyle(element) : null;
  return rect && rect.width > 0 && rect.height > 0 && (!style || (style.display !== "none" && style.visibility !== "hidden"));
};
const candidates = Array.from(document.querySelectorAll("input, textarea, [contenteditable='true']"))
  .filter((input) => {
    const type = String(input.getAttribute("type") || "").toLowerCase();
    if (["checkbox", "radio", "submit", "button", "hidden"].includes(type)) return false;
    if (input.disabled || input.readOnly) return false;
    return visible(input);
  });
if (!candidates.length) {
  return JSON.stringify({ok: false, error: "amount_input_not_found", amount});
}
const input = candidates.find((element) => /stake|amount|金额|输入/i.test([
  element.getAttribute("placeholder"),
  element.getAttribute("aria-label"),
  element.getAttribute("name"),
  element.id,
  element.className,
].join(" "))) || candidates[0];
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
input.dispatchEvent(new Event("input", {bubbles: true}));
input.dispatchEvent(new Event("change", {bubbles: true}));
const inputValue = "value" in input ? input.value : input.textContent;
const parsed = Number(String(inputValue || "").replace(/,/g, "").replace(/[^\d.]/g, ""));
const ok = Number.isFinite(parsed) && Math.abs(parsed - amount) <= 0.01;
return JSON.stringify({ok, error: ok ? "" : "amount_value_mismatch", amount, input_value: inputValue || ""});
})()`, string(body)), nil
}

func appleScriptString(value string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + replacer.Replace(value) + `"`
}
