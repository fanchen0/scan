const $ = (id) => document.getElementById(id);

async function api(path, options = {}) {
  const res = await fetch(path, options);
  const data = await res.json();
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}

async function command(path, button) {
  const original = button.textContent;
  button.disabled = true;
  button.textContent = "处理中";
  try {
    await api(path, { method: "POST" });
    await refresh();
  } catch (err) {
    alert(err.message);
  } finally {
    button.textContent = original;
    button.disabled = false;
  }
}

function fmtTime(value) {
  if (!value || value.startsWith("0001-")) return "-";
  return new Date(value).toLocaleString();
}

function fmtNum(value, digits = 2) {
  const n = Number(value || 0);
  return n.toLocaleString(undefined, { maximumFractionDigits: digits, minimumFractionDigits: digits });
}

function renderMetrics(status) {
  const rows = [
    ["标准 JSON", status.assets_loaded ? "Loaded" : "Missing", status.asset_ready_for_scan ? "ready_for_scan" : status.last_error || "-"],
    ["Raybet WSS", status.raybet_wss, "只更新 watchlist"],
    ["Stake API", status.stake_api, "目标 fixture 轮询"],
    ["匹配比赛", status.matched_event_count, `${status.raw_match_count} raw matches`],
    ["Watchlist", status.watchlist_count, "标准盘口 + 对冲组"],
    ["机会", status.opportunity_count, `last ${fmtTime(status.last_rebuild_at)}`],
  ];
  $("metrics").innerHTML = rows.map(([label, value, hint]) => `
    <div class="metric"><span>${label}</span><strong>${value ?? "-"}</strong><span>${hint ?? ""}</span></div>
  `).join("");
}

function renderMatches(matches) {
  $("matchCount").textContent = matches.length;
  $("matches").innerHTML = matches.length ? matches.map((m) => `
    <div class="match">
      <b>${m.game_type} · ${m.standard_team_names.join(" vs ")}</b>
      <div class="subtle">${m.raybet_match_name}</div>
      <div class="subtle">${m.stake_match_name}</div>
      <div class="subtle">${m.order_relation} · ${m.time_diff_minutes} min · ${m.risk}</div>
    </div>
  `).join("") : `<div class="subtle">还没有匹配比赛。</div>`;
}

function renderWatchlist(items) {
  $("watchCount").textContent = items.length;
  $("watchlist").innerHTML = items.map((w) => `
    <tr>
      <td>${w.matched_event_id}</td><td>${w.hedge_group_name}</td><td>${w.scope_instance_key}</td>
      <td>${w.line_key}</td><td>${w.raybet?.runtime_ref || "-"}</td><td>${w.stake?.runtime_ref || "-"}</td>
    </tr>
  `).join("") || `<tr><td colspan="6" class="subtle">还没有 watchlist。</td></tr>`;
}

function renderOpportunities(items) {
  $("oppCount").textContent = items.length;
  $("opportunities").innerHTML = items.map((o) => `
    <tr>
      <td>${o.matched_event_id}<div class="subtle">${o.game_type}</div></td>
      <td>${o.hedge_group_name}<div class="subtle">${o.scope_instance_key} / ${o.line_key}</div></td>
      <td>${fmtNum(o.raybet.odds, 3)}<div class="subtle">${o.raybet.runtime_ref}</div></td>
      <td>${fmtNum(o.stake.odds, 3)}<div class="subtle">${o.stake.runtime_ref}</div></td>
      <td class="${o.edge_pct >= 0 ? "good" : "bad"}">${fmtNum(o.edge_pct, 4)}%</td>
      <td>R ${fmtNum(o.raybet_stake)} / S ${fmtNum(o.stake_stake)}<div class="subtle">profit ${fmtNum(o.expected_profit)}</div></td>
    </tr>
  `).join("") || `<tr><td colspan="6" class="subtle">当前没有达到阈值的机会。</td></tr>`;
}

async function refresh() {
  const [status, matches, watchlist, opportunities] = await Promise.all([
    api("/api/status"),
    api("/api/matches"),
    api("/api/watchlist"),
    api("/api/opportunities"),
  ]);
  renderMetrics(status);
  renderMatches(matches.matches || []);
  renderWatchlist(watchlist.watchlist || []);
  renderOpportunities(opportunities.opportunities || []);
}

$("reloadAssets").addEventListener("click", (e) => command("/api/assets/reload", e.currentTarget));
$("collect").addEventListener("click", (e) => command("/api/collect", e.currentTarget));
$("rebuild").addEventListener("click", (e) => command("/api/scan/rebuild", e.currentTarget));

const events = new EventSource("/api/events");
events.onmessage = () => refresh().catch(console.error);
refresh().catch((err) => {
  $("metrics").innerHTML = `<div class="metric"><span>启动状态</span><strong class="bad">Error</strong><span>${err.message}</span></div>`;
});
