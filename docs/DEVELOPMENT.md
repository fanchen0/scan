# Scan Development Notes

状态：开发中  
最后同步：2026-06-14  
项目目录：`/Users/mrhuan/Documents/scan`

## 1. 项目定位

`scan` 是独立 Go 扫水程序，不调用 BZH 的采集接口，不复用 BZH 服务运行态。

本程序只消费 BZH 已导出的 `bzh.standardization.v2` JSON，然后在 `scan` 内独立完成：

1. 重新采集 Raybet / Stake 当前未开赛电竞比赛和初始盘口。
2. 重建扫描前先清理数据库中过期开赛或状态不可扫的比赛，并连同原始盘口、live odds、赔率事件一起删除。
3. 先匹配两个平台同游戏类型、同一场比赛。
4. 再匹配标准盘口和标准对冲组。
5. 只对已匹配比赛、已匹配盘口、且属于对冲组的盘口更新赔率。
6. 计算扫水机会、edge 和投注金额分配。

## 2. 标准化 JSON 放置位置

默认读取路径：

```text
/Users/mrhuan/Documents/scan/data/bzh-standardization-production.json
```

对应配置：

```text
BZH_EXPORT_JSON_PATH=data/bzh-standardization-production.json
```

要求：

- JSON 必须是 `schema_version=bzh.standardization.v2`。
- JSON 必须是 production 导出。
- JSON 必须 `ready_for_scan=true`。
- 必须在 `tables` 内包含 `provider_team_mappings`、`provider_signature_mappings`、`standard_hedge_groups`。
- 支持全量导出文件：`game_type=null` 表示包含多个游戏类型，scan 会按每条映射自己的 `game_type` 参与匹配。

放好 JSON 后，可在页面点击“加载标准 JSON”，或调用：

```sh
curl -X POST http://127.0.0.1:8787/api/assets/reload
```

## 3. 运行方式

启动后端：

```sh
cd /Users/mrhuan/Documents/scan
go run ./cmd/scan
```

默认地址：

```text
http://127.0.0.1:8787
```

当前 Web UI 是 Go embed 打包进单二进制的静态页面，不需要单独启动前端服务。

## 4. 关键配置

程序启动时会先读取项目根目录 `.env`，再读取系统环境变量；如果同名系统环境变量已存在，以系统环境变量为准。

```text
SCAN_ADDR=127.0.0.1:8787
SCAN_DB_PATH=data/scan.db
BZH_EXPORT_JSON_PATH=data/bzh-standardization-production.json

RAYBET_WSS_URL=wss://incpsocket.esportsworldlink.com/socketcluster/

STAKE_API_KEY=
STAKE_ODDS_DATA_BASE=https://odds-data.stake.com
STAKE_POLL_SECONDS=3
STAKE_POLL_FIXTURE_TIMEOUT_SECONDS=5

SCAN_BANKROLL=1000
SCAN_MIN_EDGE_PCT=0
SCAN_BETSLIP_DRIVER=cdp
SCAN_CHROME_CDP_URL=http://127.0.0.1:9222
```

当前本地 `.env` 已从 `/Users/mrhuan/Documents/bzh/.env` 生成：

- `MVP_STAKE_API` 已转换为 `STAKE_API_KEY`。
- `MVP_RAYBET_API_BASE_URLS` 已转换为 `RAYBET_API_BASES`。
- `MVP_RAYBET_ORIGIN`、`MVP_RAYBET_TIMEOUT_SECONDS`、`MVP_RAYBET_MAX_PAGES` 已转换为当前 scan 程序识别的 Raybet 配置。
- `.env` 和 `.env.*` 已被 `.gitignore` 排除，不进入提交。

当前如果未配置：

- `RAYBET_WSS_URL`：默认使用 `wss://incpsocket.esportsworldlink.com/socketcluster/`，通常显示 `idle` 或连接后的实时状态。
- `STAKE_API_KEY`：Stake 状态显示 `missing_api_key`。

## 5. 投注单自动打开

### 5.1 驱动选择

当前默认使用 CDP 驱动：

```text
SCAN_BETSLIP_DRIVER=cdp
```

可选值：

- `cdp`：macOS / Windows 都使用 Chrome DevTools Protocol。
- `applescript`：只在 macOS 使用 AppleScript。
- `auto`：macOS 使用 AppleScript，其他系统使用 CDP。

后续调试 Stake/Raybet 投注单，优先使用 `cdp`，这样 macOS 和 Windows 走同一套点击/填金额逻辑。

### 5.2 macOS

macOS 当前使用 Google Chrome + AppleScript：

- Raybet：打开比赛页，按现有 JS 定位目标盘口，点击赔率，填入 Raybet 人民币金额。
- Stake：打开英文比赛页，按现有 JS 定位目标盘口，点击赔率，填入 Stake USDT 金额。

Chrome 需要允许 AppleScript 执行页面 JavaScript：

```text
Chrome 菜单栏 -> 查看 -> 开发者 -> 允许 Apple 事件中的 JavaScript
```

### 5.3 Windows / Chrome DevTools Protocol

Windows 不走 AppleScript，改走 Chrome DevTools Protocol：

1. Chrome 启动时开启远程调试端口。
2. Go 后端连接 `SCAN_CHROME_CDP_URL`。
3. 后端新开 Chrome 标签。
4. 复用当前 Stake / Raybet 页面 JS 定位逻辑，找到目标赔率按钮和视口坐标。
5. 使用 CDP `Input.dispatchMouseEvent` 发送 Chrome 原生鼠标点击，再填入金额。

默认连接：

```text
SCAN_CHROME_CDP_URL=http://127.0.0.1:9222
```

Windows 示例启动命令：

```bat
start "" "C:\Program Files\Google\Chrome\Application\chrome.exe" --remote-debugging-port=9222 --user-data-dir="%LOCALAPPDATA%\Google\Chrome\User Data\scan-cdp"
```

如果 Chrome 安装在 x86 路径：

```bat
start "" "C:\Program Files (x86)\Google\Chrome\Application\chrome.exe" --remote-debugging-port=9222 --user-data-dir="%LOCALAPPDATA%\Google\Chrome\User Data\scan-cdp"
```

注意：

- Go 后端和 Chrome 必须在同一台 Windows 机器上。
- `9222` 只建议监听本机 `127.0.0.1`，不要暴露到公网或局域网。
- 使用独立 `scan-cdp` 用户目录更安全，但首次打开 Stake/Raybet 可能需要重新过登录、语言或风控验证。
- 如果要复用已登录 Chrome 用户目录，必须先完全关闭 Chrome，否则用户目录可能被锁。
- Stake 当前会强制切到英文页面后再定位盘口，避免中文翻译导致文本匹配失败。
- CDP 连接失败时，程序会退回到只打开官网页面，并在接口返回里提示需要用 `--remote-debugging-port=9222` 启动 Chrome。

## 6. 赔率更新协议确认

### 6.1 Raybet WSS

确认时间：2026-06-11。

Chrome 侧观察：

- 用户 Chrome 中已打开的 `https://www.ray003.com/` 页面加载了 Raybet 前端脚本。
- 页面脚本包含 `socketcluster-client`，并出现 `#handshake`、`#subscribe`、`#1`、`#2` 等 SocketCluster 协议字段。
- Chrome 插件因浏览器安全策略拒绝打开临时 `data:` 探测页，所以最终使用本地 WebSocket 客户端按同一协议完成连通验证。

连接地址：

```text
wss://incpsocket.esportsworldlink.com/socketcluster/
```

握手流程：

```json
{"event":"#handshake","data":{"authToken":null},"cid":1}
```

服务端确认示例：

```json
{"rid":1,"data":{"id":"...","pingTimeout":20000,"isAuthenticated":false}}
```

收到 `rid=1` 后订阅全局比赛赔率频道：

```json
{"event":"#subscribe","data":{"channel":"match"},"cid":2}
```

服务端订阅确认：

```json
{"rid":2}
```

心跳规则：

```text
收到: #1
发送: #2
```

实测服务端约 8 秒发送一次 `#1`，握手返回的 `pingTimeout` 为 20000ms。

赔率推送样本：

```json
{
  "event": "#publish",
  "data": {
    "channel": "match",
    "data": {
      "source": "odds",
      "odds": [
        {
          "id": 74160289,
          "match_id": 38396632,
          "odds": "2.41",
          "last_update": "1781137043",
          "status": 1
        }
      ]
    }
  }
}
```

实现约束：

- Raybet WSS 客户端必须先握手，再订阅 `match`。
- 只处理 `event="#publish"` 且 `data.channel="match"` 且 `data.data.source="odds"` 的赔率消息。
- `odds[].id` 对应 Raybet `odds_id`。
- 运行时更新 key 使用 `match_id + odds_id` 命中 watchlist；未命中 watchlist 的推送直接忽略。
- Raybet `odds` 字段按欧赔/decimal odds 处理；`status=1` 且 `odds > 1` 才视为可用，其他状态标记 unavailable。
- Raybet 初始采集从 `bet_limit=[min,max]` 或 `bet_limit_min/bet_limit_max` 读取盘口投注限额，写入 `min_stake`、`max_stake`、`limit_currency=CNY`；当前只处理 Raybet 限额，不处理 Stake。
- `last_update` 原样保留，用于 UI 展示和新旧更新判断。

当前 Go 实现：

- `internal/scan/realtime.go` 已实现 SocketCluster 握手、订阅 `match` 和 `#1/#2` 心跳。
- 第一版固定订阅 `match`，不再依赖 `RAYBET_WSS_SUBSCRIBE_TEMPLATE` 做逐比赛订阅。
- 命中 watchlist 的 Raybet 更新会写入 `live_odds`，套回 `watchlist`，并重算 `opportunities`。
- `/api/status.raybet_wss_stats` 已增加原始 WSS 观测计数：
  - `total_messages`：收到的 WSS 消息总数，包含心跳和非赔率消息。
  - `publish_odds_messages`：收到的 `#publish / match / source=odds` 消息数。
  - `publish_odds_records`：收到的 Raybet odds 记录数。
  - `watchlist_hit_records`：按 `match_id + odds_id` 命中当前 watchlist 的记录数。
  - `changed_records`：命中 watchlist 且相对上一条已知赔率发生数值变化的记录数。
  - `last_publish_sample`：最后一批 Raybet odds 推送样本，保留 `match_id`、`odds_id`、`odds`、`status`、`last_update`、是否命中 watchlist、是否变价。

### 6.2 Stake HTTP 轮询

确认来源：`/Users/mrhuan/Documents/biaozhunhua/mvp/stake.md` 和 BZH 当前 Stake 采集器。

Stake 赔率更新不走 WSS，第一版按 odds-data HTTP 目标轮询：

```text
GET https://odds-data.stake.com/fixtures/{fixture}
X-API-KEY: <STAKE_API_KEY>
Accept: application/json
```

轮询策略：

- 默认 `STAKE_POLL_SECONDS=3`。
- 默认单 fixture 轮询超时 `STAKE_POLL_FIXTURE_TIMEOUT_SECONDS=5`，避免慢 fixture 拖住整轮 watchlist 更新。
- 只轮询 watchlist 涉及的 Stake fixture。
- 每次响应只解析 watchlist 命中的 market/outcome。
- Stake `outcome.odds` 字段按欧赔/decimal odds 处理；`outcome.active=true`、market 状态可用、赔率 `> 1` 才参与扫水计算。
- 未命中 watchlist 的 fixture、market、outcome 不进入 `live_odds` 更新。

赔率格式说明：

- 当前 Raybet 和 Stake 采集值都是欧赔/十进制赔率，例如 `1.60`、`2.17`、`14.00`。
- “让分/总分/地图胜者”是盘口玩法，不代表赔率格式是亚赔。
- 扫水公式 `1/raybet_odds + 1/stake_odds` 只适用于欧赔。
- `decimal_odds<=1` 表示该赔率不是有效欧赔，通常是关闭、不可投注或空值，不参与本轮计算。

实现注意：

- Stake 文档和实测都以 fixture `slug` 请求 `/fixtures/{fixture}`；采集阶段已保留 `fixture.slug` 到 `provider_match_slug`。
- watchlist 中的 Stake market 会携带 `provider_match_id` 和 `provider_match_slug`；轮询优先使用 slug，缺失时才回退到 ID。

## 6. 本地数据

本程序使用自己的 SQLite 运行库：

```text
/Users/mrhuan/Documents/scan/data/scan.db
```

主要运行表：

- `standard_assets`：加载的 BZH 标准化 JSON 快照。
- `raw_matches`：本程序独立采集的当前未开赛比赛。
- `raw_markets`：本程序独立采集的原始盘口和投注项；Raybet 盘口会保留 `min_stake`、`max_stake`、`limit_currency=CNY`。
- `matched_events`：Raybet / Stake 已匹配比赛。
- `watchlist`：只包含需要更新赔率的标准对冲盘口。
- `live_odds`：当前赔率快照。
- `opportunities`：扫水机会快照。

`data/` 下的运行数据和本地 JSON 已在 `.gitignore` 中忽略。

## 7. API

状态：

```sh
curl http://127.0.0.1:8787/api/status
```

`/api/status` 会返回 Raybet WSS 状态、Stake poller 状态、扫描运行态、watchlist/live odds/opportunity 数量、最近 Raybet WSS 消息时间、最近 Stake 轮询时间，以及按 provider 汇总的 raw/live/watch 数量。

重新加载标准 JSON：

```sh
curl -X POST http://127.0.0.1:8787/api/assets/reload
```

独立采集当前未开赛比赛和初始盘口：

```sh
curl -X POST http://127.0.0.1:8787/api/collect
```

重建比赛匹配、盘口匹配和 watchlist。重建开始时会先清理 `raw_matches/raw_markets/live_odds` 中已经过开赛时间或状态不是未开赛的比赛，保证后续匹配和扫描只基于仍未开始的比赛。重建只生成扫描目标；如果扫描没有手动启动，不会自动开启 Raybet WSS 或 Stake 轮询：

```sh
curl -X POST http://127.0.0.1:8787/api/scan/rebuild
```

手动启动/停止扫描：

```sh
curl -X POST http://127.0.0.1:8787/api/scan/start \
  -H 'content-type: application/json' \
  -d '{"interval_seconds":1}'
curl -X POST http://127.0.0.1:8787/api/scan/stop
curl http://127.0.0.1:8787/api/scan/runtime
curl 'http://127.0.0.1:8787/api/scan/logs?limit=200'
```

扫描只处理当前 `watchlist` 中 `scan_ready=true` 且 Raybet/Stake 两边都存在的盘口。Raybet 由 WSS 推送更新，Stake 按扫描间隔并发请求 watchlist 涉及的 fixture，并只解析命中的 market/outcome。

读取结果：

```sh
curl http://127.0.0.1:8787/api/matches
curl http://127.0.0.1:8787/api/watchlist
curl http://127.0.0.1:8787/api/opportunities
curl 'http://127.0.0.1:8787/api/opportunities?min_edge_pct=-3&sizing_mode=fixed_raybet&sizing_amount=500'
curl -X POST http://127.0.0.1:8787/api/exchange-rate/refresh
curl -X POST http://127.0.0.1:8787/api/exchange-rate/manual \
  -H 'content-type: application/json' \
  -d '{"usdt_cny_rate":6.76}'
```

`/api/opportunities` 支持按本次请求重算展示金额：

- `min_edge_pct`：水位筛选，支持负值；扫描未启动时仍返回空列表。
- `sizing_mode=total`：固定总额，`sizing_amount` 表示两边总投注额。
- `sizing_mode=fixed_raybet`：固定 Raybet 投注额，Stake 金额按赔率反算。
- `sizing_mode=fixed_stake`：API 兼容旧人民币口径；扫水主页单条计算器中，固定 Stake 输入框按 USDT 口径处理。
- 返回字段包含 `sizing_mode`、`sizing_amount`、`total_stake`、`raybet_stake`、`stake_stake`、`expected_return`、`expected_profit`。

扫水主页的金额单位：

- Raybet 始终按人民币展示。
- Stake 始终主显示 USDT，并附带折合人民币。
- 固定总额和固定 Raybet 输入人民币。
- 固定 Stake 输入 USDT；页面按 `stake_cny = stake_usdt * usdt_cny_rate` 后再反算 Raybet 应投人民币。
- `GET /api/status` 返回 `exchange_rate`。程序启动时默认从 `freecurrencyrates.com` 抓取 `1 USDT = N CNY`；请求失败时使用 `SCAN_USDT_CNY_FALLBACK` 兜底，仍可用 `/api/exchange-rate/manual` 手动填写。

投注单打开：

- Raybet 投注项点击走 `GET /api/betslip/raybet/open`，macOS Chrome 支持自动打开比赛页并点中目标盘口；Windows/Linux 第一版会打开官网比赛页并提示暂不支持自动点选。
- Stake 投注项点击走 `GET /api/betslip/stake/open`，参数为 `provider_match_id`、`runtime_ref`、可选 `odds`。后端从 `scan.db` 的原始 Stake market 定位官网比赛页、盘口、投注项和赔率。
- 自动点击定位契约固定为：`market_family + scope_key/scope_aliases + line_key + selection_aliases + odds`。赔率只作辅助校验，不能单独决定点击目标。
- `market_family` 用于隔离容易串台的盘口族，例如 `map_handicap`、`kill_handicap`、`total_maps`、`total_rounds`、`map_winner`、`match_winner`、`pistol_winner`、`first_baron` 等。盘口族不一致时直接拒绝，不做模糊点击。
- Raybet 优先用 `runtime_ref`/`odds_id` 识别目标；如果页面没有暴露该 ID，才退回到严格的盘口族、作用域、投注项、赔率匹配。Raybet 地图作用域同时识别 `Map 1` 和官网常见的 `R1/R2/R3`。
- Stake 自动点击会“打开比赛页、点中对应赔率进入投注单、按当前扫水卡片计算出的 Stake 应投 USDT 填入金额框”，不会提交下注。macOS 会先通过 Stake 官方语言控件切到英文页；Windows/Linux 当前只打开英文比赛页并提示自动点选未支持。
- Stake 页面脚本会等待具体比赛盘口内容渲染，再按盘口别名、投注项别名和赔率匹配目标按钮；点击使用完整 `pointer/mouse` 事件序列，避免纯 `.click()` 不进投注单。
- 2026-06-15 已用当前 watchlist 实测：`Total Maps / Under 3.5`，Stake 页面按钮 `3.5 2.80` 被成功点中，投注单验证文本包含 `Under 3.5 / 比赛地图数 / 2.80`，并自动填入 `4 USDT`。
- 2026-06-15 修复 Stake 让分盘口误点：`Map Handicap / Galions (1.5)` 之前可能因为“让分 + Galions + 赔率接近”误点到 `比赛击杀让分盘 / Galions (17.5)`。当前自动点击要求 `line_key` 精确匹配，并排除 `击杀/kill` 盘口上下文。实测新窗口命中 `Galions (1.5) / 比赛让分 / 1.95`，自动填入 `10 USDT`。
- 2026-06-15 修复 Raybet 地图盘口定位：Raybet 页面部分地图盘口以 `R1/R2/R3` 呈现，且按钮文本可能只有队伍和赔率。当前会取按钮所属的最短盘口行，优先匹配含盘口名的行，再结合 `R1/R2/R3` 作用域确认。实测 `R1 Winner / Solary / 1.55` 命中投注单 `Winner Solary @1.55 R1`，并自动填入金额。

覆盖率诊断：

```sh
curl http://127.0.0.1:8787/api/coverage
```

`/api/coverage` 用于判断标准 JSON 覆盖率卡在哪一层：

- `raw_matches` / `raw_markets`：本程序已经采到的原始比赛和盘口。
- `team_mapped_matches`：两支队伍都能映射到标准队伍的比赛数。
- `matched_events`：Raybet / Stake 已确认为同场的比赛数。
- `matched_event_markets`：已匹配比赛内的原始盘口数。
- `signature_mapped_markets`：已匹配比赛内能命中标准盘口签名的盘口数。
- `hedge_option_markets`：命中的标准盘口中，属于 hedge group option 的盘口数。
- `watchlist`：最终进入赔率更新和扫水计算的盘口对。
- `unmapped_teams`：未映射队伍 top 样本，用于回 BZH 补队伍映射。
- `unmapped_market_signatures`：未命中盘口签名 top 样本，用于回 BZH 补标准盘口签名。
- `signature_mapped_non_hedge_top`：已映射但不属于对冲组的盘口，用于判断是否需要补 hedge group。

赔率更新审计：

```sh
curl 'http://127.0.0.1:8787/api/odds-updates?limit=100'
curl 'http://127.0.0.1:8787/api/odds-updates?provider=raybet&limit=50'
curl 'http://127.0.0.1:8787/api/odds-updates?watchlist_hit=1&limit=50'
```

`/api/odds-updates` 用于在标准化覆盖率低时继续验证程序链路：

- Raybet WSS 每条 `#publish / source=odds` 会写入审计记录，即使未命中 watchlist。
- Stake HTTP poll 只轮询 watchlist，所以 Stake 审计记录默认是 watchlist 命中。
- `raw_market_found=true` 表示该 `match_id + odds_id/runtime_ref` 能在本地 `raw_markets` 锁定到具体盘口。
- `watchlist_hit=true` 表示命中当前 watchlist。
- `live_odds_saved=true` 表示已写入 `live_odds`。
- `opportunity_recalculated=true` 表示已触发机会重算。
- `changed=true` 表示相对上一条已知 watchlist/poll 赔率发生数值变化。

实时事件：

```text
GET /api/events
```

扫描日志会通过 SSE 以 `type=scan_log` 推送；日志只保存在内存 ring buffer 中，服务重启后清空。

## 8. 已完成

- Go 后端服务。
- SQLite 本地运行库。
- BZH v2 production JSON 加载和校验。
- 独立 Raybet / Stake 采集入口。
- 比赛匹配：按 `game_type` 和标准队伍映射匹配。
- 盘口匹配：生成 BZH v2 兼容签名并命中 `provider_signature_mappings`。
- 对冲组过滤：只有进入 `standard_hedge_groups` 的盘口进入 watchlist。
- 扫水计算：`implied_sum`、`edge_pct`、是否机会。
- 投注金额分配：按总本金拆 Raybet / Stake 金额。
- API 和嵌入式 Web UI。
- SSE 事件通道。
- Raybet SocketCluster WSS：握手、订阅 `match`、心跳、`#publish/source=odds` 解析、watchlist 过滤。
- Stake 目标 fixture HTTP 轮询：按 `fixture.slug` 请求 `/fixtures/{fixture}`，只更新 watchlist 命中盘口。
- 实时赔率命中后重算 watchlist 和 opportunities。
- 覆盖率诊断 API：`GET /api/coverage`。
- Web UI 覆盖率诊断面板：展示 raw -> team mapped -> matched events -> signature mapped -> hedge options -> watchlist 漏斗，并列出 top 未映射队伍和 top 未命中盘口签名。
- 赔率更新审计 API：`GET /api/odds-updates`。
- Web UI 赔率更新审计面板：展示最近赔率更新的来源、比赛/盘口、赔率、状态、是否锁定 raw market、是否命中 watchlist、是否写入 live odds。
- 单元测试覆盖核心匹配、签名、对冲、金额分配、Raybet WSS 解析、Stake slug/markets 解析。

已验证：

```sh
go test ./...
go build ./cmd/scan
```

并已通过浏览器检查 Web UI 可正常打开。

## 9. 未完成 / 待验证

- 第一目标是“采集的赔率能正常更新”，完成标准不是机会数量，而是 Chrome 官网逐场对照：
  - Raybet 官网比赛页/列表当前可见赔率。
  - Stake 官网比赛页/列表当前可见赔率。
  - scan `/api/watchlist` 或 `/api/opportunities` 当前 live odds。
  - `/api/status` 中 `last_raybet_message_at`、`last_stake_poll_at` 持续更新。
  - Raybet 合格标准更严格：必须抓到一条 watchlist 内盘口 odds 数值变更，并同时证明 Raybet 官网页面该盘口变更、scan live odds 同步变更。只有 WSS `subscribed` 或初始值一致不算合格。
  - Stake 第一版走 HTTP 轮询，合格标准以采集准确性为主：官网页面当前赔率和 scan live odds 一致即可；持续更新由 `last_stake_poll_at` 和轮询后的 odds 对照辅助证明。
- 已完成首条真实 Chrome 对照，时间：2026-06-11 09:01 Asia/Shanghai。
  - 比赛：Team WE / Bilibili Gaming。
  - Raybet 官网列表：WE `7.79`，BLG `1.07`。
  - Stake 官网 LPL 页面：Team WE `8.00`，Bilibili Gaming `1.04`。
  - scan watchlist：
    - Raybet `final / 获胜者 / WE` = `7.79`，`final / 获胜者 / BLG` = `1.07`。
    - Stake `Match Winner - Twoway / Team WE` = `8.00`，`Match Winner - Twoway / Bilibili Gaming` = `1.04`。
  - 状态：Raybet WSS `subscribed`，Stake poller `polling`。
- 待继续扩大验证样本：
  - C9 / Team Liquid：
    - Raybet 官网列表已验证初始比赛胜负：C9 `1.69`，TL `2.12`，与 scan Raybet watchlist 一致。
    - Stake 官网已验证比赛胜负、Map 1-5 winner、Total Maps 与 scan live odds 一致：
      - Match Winner：Cloud9 `1.68`，Team Liquid `2.05`。
      - Map 1/2/3 Winner：Cloud9 `1.72`，Team Liquid `2.00`。
      - Map 4 Winner：Cloud9 `1.78`，Team Liquid `1.92`。
      - Map 5 Winner：Cloud9 `1.85`，Team Liquid `1.85`。
      - Total Maps：Over 3.5 `1.28` / Under 3.5 `3.30`；Over 4.5 `2.40` / Under 4.5 `1.50`。
    - C9/TL 的 Stake 官网有比赛让分，但当前 watchlist 未纳入对应 handicap 对冲项，因此 handicap 只能作为采集可见项，暂不能作为 watchlist 更新验证项。
  - Raybet：
    - 已启动 watchlist odds 数值变更监控，等待真实 WSS 变价样本；未抓到数值变更前，不判定 Raybet 赔率更新合格。
    - 2026-06-11 约 09:26-09:41 Asia/Shanghai 已连续监控 15 分钟：Raybet WSS 保持 `subscribed`，`last_raybet_message_at` 持续更新，但 54 条 watchlist 内未出现 odds 数值变化，结论为本轮未通过 Raybet 更新验收。
    - 2026-06-11 约 10:06-10:58 Asia/Shanghai 执行 1 小时监控时发现 Raybet WSS 在 10:55:36 后异常断开，状态 `close 1006 unexpected EOF`；已修复为断线后自动重连。
    - 2026-06-11 11:01:32-12:01:33 Asia/Shanghai 使用自动重连版本重新执行 1 小时监控：Raybet WSS 心跳全程 `subscribed`，但 54 条 watchlist 内没有 odds 数值变化。结论：长连接稳定性通过本轮观察，Raybet 赔率更新验收仍等待真实变价样本。
    - 2026-06-11 17:15-17:16 Asia/Shanghai 新增原始 WSS 计数后确认：Raybet 确实持续收到形如 `#publish / match / source=odds` 的赔率推送，约 1 分钟内 `publish_odds_messages=265`、`publish_odds_records=265`。样本包括 `match_id=38397210`、`odds_id=74151730`、`odds=2.25`、`status=2`，以及 `match_id=38397210`、`odds_id=74173748`、`odds=1.60`、`status=2`。这些样本未命中当前 54 条 watchlist，所以 `watchlist_hit_records=0`、`changed_records=0`。结论更新为：不是 Raybet WSS 没有 odds 推送，而是当前收到的真实推送尚未命中本程序的 watchlist 盘口；Raybet 更新验收仍需等待 watchlist 内 `match_id + odds_id` 真实变价并用 Chrome 官网页面对照确认。
    - 2026-06-11 18:05 Asia/Shanghai 针对非 watchlist 盘口做官网闭环验证：`match_id=38397210`、`odds_id=74152966` 锁定为 `PARIVISION vs 9z / 地图2 / 回合让分 / PARIVISION让分-2.5`；临时 WSS 监听抓到 `odds=1.83`，Chrome 打开 `https://www.ray003.com/match/38397210` 后同一盘口显示 `1.83`。结论：Raybet WSS 的 `match_id + odds_id` 能准确锁定官网具体盘口，且赔率与官网显示一致。未写入本程序 `live_odds` 的原因是该比赛不在当前 watchlist。
    - 2026-06-12 11:19 Asia/Shanghai 使用全量 production 标准化文件重新 collect + rebuild 后，命中 20 场 matched events 和 510 条 watchlist。Raybet WSS 抓到 watchlist 内真实变价：`match_id=38397890`，`odds_id=74179311`，`final / 获胜者 / FUT Esports` 从 `1.74` 更新到 `1.72`；`odds_id=74179312`，`final / 获胜者 / G2 Esports` 从 `2.07` 更新到 `2.10`。两条更新均写入 `live_odds`，并触发 opportunity 重算。
    - 2026-06-12 11:20 Asia/Shanghai 使用 Chrome 打开 Raybet 官网首页列表，官方同一场 `FUT Esports - VS - G2 Esports` 显示 FUT `1.72`、G2 `2.10`，与 WSS 更新后 scan `live_odds` 完全一致。结论：Raybet watchlist 内赔率更新链路已完成首条真实闭环验收。
  - 后续继续扩大样本：继续等待更多 watchlist 内 Raybet 真实变价，并抽查不同游戏、不同盘口类型的 Stake 官网准确性。
- 当前标准 JSON 是本地运行文件：
  - 正式使用时，需要保持 BZH production 导出同步到 `data/bzh-standardization-production.json`。
- 2026-06-11 覆盖率诊断当前真实结果：
  - raw matches：95。
  - raw markets：25112。
  - team mapped matches：6。
  - matched events：3。
  - matched event markets：2257。
  - signature mapped markets：270。
  - hedge option markets：220。
  - watchlist：54。
  - 按游戏看，LOL 当前贡献 54 条 watchlist；CS2 已有 1 场 matched event，但 hedge option markets 为 0，所以暂未进入 watchlist。
  - top 队伍缺口集中在 Raybet CF 队伍，如 `AG`、`Evolution Power`、`KZ`、`TLG`、`白鲨`。
  - top 盘口签名缺口集中在 Stake CS2 `Map N - Round Handicap (Incl. Overtime)`。
- 2026-06-12 赔率更新审计验证：
  - 新增 `odds_update_events` 表，保留最近 5000 条赔率更新审计记录。
  - Raybet WSS 非 watchlist 推送已能落审计表，例如 `provider=raybet`、`watchlist_hit=false`、`live_odds_saved=false`。
  - Stake HTTP poll watchlist 命中已能落审计表，例如 `Match Winner - Twoway / Team WE`、`watchlist_hit=true`、`raw_market_found=true`、`live_odds_saved=true`、`opportunity_recalculated=true`。
- 2026-06-12 全量 BZH production 导出已切换到 scan 当前运行文件：
  - 来源文件：`bzh-standardization-all-production.json`。
  - 当前使用路径：`data/bzh-standardization-production.json`。
  - 旧低覆盖文件已备份为：`data/bzh-standardization-production.20260612-102950.bak.json`。
  - 全量文件校验结果：`schema_version=bzh.standardization.v2`、`export_mode=production`、`game_type=null`、`ready_for_scan=true`。
  - 全量文件包含：`provider_team_mappings=360`、`provider_signature_mappings=106`、`standard_hedge_groups=39`。
  - reload + rebuild 后当前真实结果：`matched_events=3`、`watchlist=115`、`opportunities=1`。
  - 已修复实时赔率更新并发覆盖问题：赔率命中后只重算 `opportunities`，不再删除重写 `watchlist`；`/api/watchlist` 返回时动态叠加 `live_odds`。
- 2026-06-12 重新 collect + rebuild 后当前真实结果：
  - raw matches：113。
  - raw markets：26886。
  - team mapped matches：71。
  - matched events：20。
  - signature mapped markets：2074。
  - hedge option markets：2074。
  - watchlist：510。
  - 按游戏看，LOL 7 场 matched events / 252 条 watchlist，CS2 10 场 matched events / 240 条 watchlist，DOTA2 3 场 matched events / 18 条 watchlist。
  - Stake 官网验证样本：`https://stake.com/zh/sports/esports/counter-strike-2/intel-extreme-masters-cologne-major-2026/695461-fut-esports-g2-esports`，页面“比赛获胜者 - Two 路线”显示 FUT Esports `1.72`、G2 Esports `2.00`，与 scan Stake `live_odds` 一致。
  - 已修复 Raybet 无时区开赛时间解析：Raybet `2026-06-12 19:30:00` 按 Asia/Shanghai 解析；FUT/G2 当前 Raybet 与 Stake 开赛时间均为 `2026-06-12T19:30:00+08:00`，`time_diff_minutes=0`。
  - 已优化 Stake 目标轮询：fixture 并发限流刷新，单 fixture 默认 5 秒超时；未发生赔率/状态变化的盘口只写 `odds_update_events` 审计，不重复写 `live_odds` 和重算机会。验证结果：`last_stake_poll_at` 已在 510 条 watchlist 下正常刷新。

## 10. 下一步

1. 继续执行真实流程：

```sh
curl -X POST http://127.0.0.1:8787/api/assets/reload
curl -X POST http://127.0.0.1:8787/api/collect
curl -X POST http://127.0.0.1:8787/api/scan/rebuild
curl http://127.0.0.1:8787/api/matches
curl http://127.0.0.1:8787/api/watchlist
curl http://127.0.0.1:8787/api/opportunities
```

2. 用 Chrome 官网页面继续逐项验证 watchlist。
3. 验证 Raybet 只更新 watchlist 中的 `match_id + odds_id`。
4. 验证 Stake 只轮询 watchlist 中的目标 fixture/market/outcome。
5. 如果 Stake 层级采集仍偏慢，下一步改为优先使用 `/sport/{sport}/fixture` 或 `/schedule/sport/{sport}` 缩短采集路径。
