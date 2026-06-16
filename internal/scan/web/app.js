const $ = (id) => document.getElementById(id);

let refreshTimer = null;
let refreshInFlight = false;
let commandInFlight = false;
let expandedMatches = new Set();
let lastMatches = [];
let lastMatchById = new Map();
let lastWatchByMatch = new Map();
let lastOpportunities = [];
let lastScanRunning = false;
let lastExchangeRate = { status: "missing", usdt_cny_rate: 0 };
let lastStatus = null;
let scanLogs = [];
let opportunitySizing = loadOpportunitySizing();
let opportunitySeenAt = loadOpportunitySeenAt();
let opportunityNotificationIDs = new Set();
let opportunityNotificationInitialized = false;
let opportunitySound = null;
let opportunitySoundLastPlayedAt = 0;
let opportunityAudioContext = null;
let opportunityAudioBufferPromise = null;
let opportunitySoundUnlocked = false;
let alertSoundHealthHTML = "";
let alertSoundHealthUntil = 0;
let scanStatusExpanded = window.localStorage.getItem("scan.statusExpanded") === "true";
let calculatorFixedSide = window.localStorage.getItem("scan.calculatorFixedSide") || "raybet";

const opportunitySoundURL = "/alert.mp3";
const scanCommandHeader = "X-Scan-Command";

const savedEdgeFilter = window.localStorage.getItem("scan.edgeFilter");
if (savedEdgeFilter !== null && $("edgeFilter")) {
  $("edgeFilter").value = savedEdgeFilter;
}

async function api(path, options = {}) {
  const request = { ...options };
  const method = (request.method || "GET").toUpperCase();
  if (method !== "GET" && method !== "HEAD") {
    request.headers = { ...(request.headers || {}), [scanCommandHeader]: "1" };
  }
  const res = await fetch(path, request);
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}

function postJSON(path, body = {}) {
  return api(path, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(body),
  });
}

function ensureOpportunitySound() {
  if (opportunitySound) return opportunitySound;
  opportunitySound = $("opportunityAlertSound") || (typeof Audio === "undefined" ? null : new Audio(opportunitySoundURL));
  if (!opportunitySound) return null;
  opportunitySound.preload = "auto";
  return opportunitySound;
}

function ensureOpportunityAudioContext() {
  if (opportunityAudioContext) return opportunityAudioContext;
  const AudioContextType = window.AudioContext || window.webkitAudioContext;
  if (!AudioContextType) return null;
  opportunityAudioContext = new AudioContextType();
  return opportunityAudioContext;
}

function loadOpportunityAudioBuffer() {
  const context = ensureOpportunityAudioContext();
  if (!context) return null;
  if (!opportunityAudioBufferPromise) {
    opportunityAudioBufferPromise = fetch(opportunitySoundURL, { cache: "no-store" })
      .then((res) => {
        if (!res.ok) throw new Error(`alert sound ${res.status}`);
        return res.arrayBuffer();
      })
      .then((body) => context.decodeAudioData(body))
      .catch((err) => {
        opportunityAudioBufferPromise = null;
        throw err;
      });
  }
  return opportunityAudioBufferPromise;
}

function primeOpportunitySound() {
  const audio = ensureOpportunitySound();
  if (audio) audio.load();
  loadOpportunityAudioBuffer();
}

async function unlockOpportunitySound() {
  primeOpportunitySound();
  const context = ensureOpportunityAudioContext();
  if (context?.state === "suspended") {
    await context.resume();
  }
  opportunitySoundUnlocked = true;
}

async function playOpportunitySound(force = false) {
  const now = Date.now();
  if (!force && now - opportunitySoundLastPlayedAt < 1000) return false;
  opportunitySoundLastPlayedAt = now;
  const context = ensureOpportunityAudioContext();
  if (context && (opportunitySoundUnlocked || force)) {
    try {
      if (context.state === "suspended") await context.resume();
      const buffer = await loadOpportunityAudioBuffer();
      const source = context.createBufferSource();
      source.buffer = buffer;
      source.connect(context.destination);
      source.start(0);
      return true;
    } catch (_) {
      opportunitySoundLastPlayedAt = 0;
    }
  }
  const audio = ensureOpportunitySound();
  if (!audio) return false;
  try {
    audio.pause();
    audio.currentTime = 0;
  } catch (_) {
    // Some browsers reject seeking before metadata is ready; play can still work.
  }
  audio.muted = false;
  const playPromise = audio.play();
  if (!playPromise?.then) return true;
  return playPromise.then(() => true).catch(() => {
    opportunitySoundLastPlayedAt = 0;
    return false;
  });
}

function opportunityIDSet(items) {
  return new Set((items || []).map((item) => item?.id).filter(Boolean));
}

function resetOpportunityNotificationTracking() {
  opportunityNotificationIDs = new Set();
  opportunityNotificationInitialized = false;
}

function showAlertSoundHealth(html) {
  alertSoundHealthHTML = html;
  alertSoundHealthUntil = Date.now() + 5000;
  $("healthLine").innerHTML = html;
}

function armOpportunityNotificationFromEmpty() {
  opportunityNotificationIDs = new Set();
  opportunityNotificationInitialized = true;
}

function notifyNewOpportunities(opportunities) {
  const nextIDs = opportunityIDSet(opportunities);
  if (!opportunityNotificationInitialized) {
    opportunityNotificationIDs = nextIDs;
    opportunityNotificationInitialized = true;
    return;
  }
  const hasNewOpportunity = [...nextIDs].some((id) => !opportunityNotificationIDs.has(id));
  opportunityNotificationIDs = nextIDs;
  if (hasNewOpportunity) playOpportunitySound();
}

function fmtNum(value) {
  return Number(value || 0).toLocaleString();
}

function fmtTime(value) {
  if (!value || (typeof value === "string" && value.startsWith("0001-"))) return "-";
  return new Date(value).toLocaleString();
}

function fmtOdds(value) {
  const n = Number(value || 0);
  return n > 0 ? n.toFixed(3) : "-";
}

function fmtPct(value) {
  return `${Number(value || 0).toFixed(2)}%`;
}

function fmtMoney(value) {
  return Number(value || 0).toFixed(2);
}

function fmtInputAmount(value) {
  const n = Number(value || 0);
  return Number.isFinite(n) ? String(n) : "";
}

function parseDecimalInput(value) {
  const raw = String(value || "").trim().replace(/,/g, "");
  if (!raw || raw === ".") return NaN;
  const parsed = Number(raw);
  return Number.isFinite(parsed) ? parsed : NaN;
}

function fmtCNY(value) {
  return `¥${fmtMoney(value)}`;
}

function raybetIntegerStake(value) {
  const n = Number(value || 0);
  return Number.isFinite(n) && n > 0 ? Math.round(n) : 0;
}

function fmtCNYInteger(value) {
  const amount = raybetIntegerStake(value);
  return amount > 0 ? `¥${amount.toLocaleString()}` : "¥0";
}

function fmtLimitAmount(value) {
  const n = Number(value || 0);
  if (!Number.isFinite(n) || n <= 0) return "";
  if (Math.round(n) === n) return `¥${n.toLocaleString()}`;
  return `¥${fmtMoney(n)}`;
}

function marketStakeLimitText(market) {
  const currency = String(market?.limit_currency || "").toUpperCase();
  const minStake = Number(market?.min_stake || 0);
  const maxStake = Number(market?.max_stake || 0);
  if (currency !== "CNY" || (minStake <= 0 && maxStake <= 0)) return "";
  if (minStake > 0 && maxStake > 0) return `限额 ${fmtLimitAmount(minStake)}-${fmtLimitAmount(maxStake)}`;
  if (minStake > 0) return `限额 ≥${fmtLimitAmount(minStake)}`;
  return `限额 ≤${fmtLimitAmount(maxStake)}`;
}

function raybetMaxStakeForSizing(market) {
  if (String(market?.provider || "").toLowerCase() !== "raybet") return 0;
  const maxStake = Number(market?.max_stake || 0);
  if (!Number.isFinite(maxStake) || maxStake <= 0) return 0;
  const currency = String(market?.limit_currency || "").trim().toUpperCase();
  if (currency && currency !== "CNY") return 0;
  return maxStake;
}

function fmtUSDT(value) {
  return `${fmtMoney(value)} USDT`;
}

function edgeFilterValue() {
  const raw = $("edgeFilter")?.value ?? "0";
  const value = Number(raw);
  return Number.isFinite(value) ? value : 0;
}

function validSizingMode(mode) {
  return ["total", "fixed_raybet", "fixed_stake"].includes(mode);
}

function loadOpportunitySizing() {
  try {
    const raw = window.localStorage.getItem("scan.opportunitySizing") || "{}";
    return new Map(Object.entries(JSON.parse(raw)));
  } catch (_) {
    return new Map();
  }
}

function persistOpportunitySizing() {
  window.localStorage.setItem("scan.opportunitySizing", JSON.stringify(Object.fromEntries(opportunitySizing)));
}

function loadOpportunitySeenAt() {
  try {
    const raw = window.localStorage.getItem("scan.opportunitySeenAt") || "{}";
    return new Map(Object.entries(JSON.parse(raw)));
  } catch (_) {
    return new Map();
  }
}

function persistOpportunitySeenAt() {
  window.localStorage.setItem("scan.opportunitySeenAt", JSON.stringify(Object.fromEntries(opportunitySeenAt)));
}

function resetOpportunitySeenAt() {
  opportunitySeenAt = new Map();
  window.localStorage.removeItem("scan.opportunitySeenAt");
}

function reconcileOpportunitySeen(opportunities) {
  const now = Date.now();
  let offset = 0;
  for (const opp of opportunities || []) {
    if (!opp?.id) continue;
    const backendSeenAt = parseStartTime(opp.first_seen_at);
    if (!opportunitySeenAt.has(opp.id)) {
      opportunitySeenAt.set(opp.id, new Date(backendSeenAt || (now + offset)).toISOString());
      offset += 1;
    } else if (backendSeenAt) {
      const localSeenAt = parseStartTime(opportunitySeenAt.get(opp.id));
      if (!localSeenAt || backendSeenAt < localSeenAt) {
        opportunitySeenAt.set(opp.id, new Date(backendSeenAt).toISOString());
      }
    }
  }
  persistOpportunitySeenAt();
}

function durationText(ms) {
  const seconds = Math.max(0, Math.floor(ms / 1000));
  if (seconds < 60) return `${seconds}秒`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}分${seconds % 60}秒`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}小时${minutes % 60}分`;
  const days = Math.floor(hours / 24);
  return `${days}天${hours % 24}小时`;
}

function parseStartTime(value) {
  if (!value || (typeof value === "string" && value.startsWith("0001-"))) return null;
  const time = new Date(value).getTime();
  return Number.isFinite(time) ? time : null;
}

function opportunitySeenTime(opp) {
  return parseStartTime(opportunitySeenAt.get(opp?.id)) || parseStartTime(opp?.first_seen_at) || Number.MAX_SAFE_INTEGER;
}

function opportunityAgeText(opp) {
  const time = opportunitySeenTime(opp);
  if (!Number.isFinite(time) || time === Number.MAX_SAFE_INTEGER) return "刚出现";
  return durationText(Date.now() - time);
}

function sortOpportunitiesBySeen(items) {
  return [...(items || [])].sort((a, b) => {
    const diff = opportunitySeenTime(a) - opportunitySeenTime(b);
    if (diff !== 0) return diff;
    return String(a?.id || "").localeCompare(String(b?.id || ""));
  });
}

function nextMatchStartTime(match) {
  const times = [
    parseStartTime(match?.raybet_start_time),
    parseStartTime(match?.stake_start_time),
  ].filter((time) => time && time > Date.now());
  if (!times.length) return null;
  return Math.min(...times);
}

function startCountdownText(match) {
  const start = nextMatchStartTime(match);
  if (!start) return "";
  const remaining = start - Date.now();
  if (remaining <= 0 || remaining >= 30 * 60 * 1000) return "";
  return `距开赛 ${durationText(remaining)}`;
}

function renderStartWarning(match) {
  const label = startCountdownText(match);
  return label ? `<div class="start-countdown">${text(label)}</div>` : "";
}

function sizingModeText(mode) {
  switch (mode) {
    case "fixed_raybet":
      return "固定 Raybet";
    case "fixed_stake":
      return "固定 Stake";
    default:
      return "固定总额";
  }
}

function amountLabelText(mode) {
  if (mode === "fixed_stake") return "金额 (USDT)";
  return "金额 (人民币)";
}

function opportunitiesPath() {
  const params = new URLSearchParams({
    min_edge_pct: String(edgeFilterValue()),
  });
  return `/api/opportunities?${params.toString()}`;
}

function exchangeRateValue() {
  const rate = Number(lastExchangeRate?.usdt_cny_rate || 0);
  return Number.isFinite(rate) && rate > 0 ? rate : 0;
}

function defaultSizing() {
  const mode = window.localStorage.getItem("scan.sizingMode");
  const amount = Number(window.localStorage.getItem("scan.sizingAmount") || 1000);
  return {
    mode: validSizingMode(mode) ? mode : "total",
    amount: Number.isFinite(amount) && amount > 0 ? amount : 1000,
  };
}

function sizingForOpportunity(id) {
  const fallback = defaultSizing();
  const saved = opportunitySizing.get(id);
  if (!saved) return fallback;
  const amount = Number(saved.amount);
  return {
    mode: validSizingMode(saved.mode) ? saved.mode : fallback.mode,
    amount: Number.isFinite(amount) && amount > 0 ? amount : fallback.amount,
  };
}

function saveOpportunitySizing(id, sizing) {
  if (!id) return;
  const amount = Number(sizing.amount);
  if (!validSizingMode(sizing.mode) || !Number.isFinite(amount) || amount <= 0) return;
  opportunitySizing.set(id, { mode: sizing.mode, amount });
  window.localStorage.setItem("scan.sizingMode", sizing.mode);
  window.localStorage.setItem("scan.sizingAmount", String(amount));
  persistOpportunitySizing();
}

function calculateSizing(mode, amount, raybetOdds, stakeOdds, raybetMarket = null) {
  const rbOdds = Number(raybetOdds || 0);
  const stOdds = Number(stakeOdds || 0);
  const value = Number(amount || 0);
  const rate = exchangeRateValue();
  const raybetMaxStake = raybetMaxStakeForSizing(raybetMarket);
  if (value <= 0 || rbOdds <= 1 || stOdds <= 1) {
    return { raybetStake: 0, stakeStake: 0, stakeUSDT: null, totalStake: 0, expectedReturn: 0, expectedProfit: 0, raybetCapped: false, raybetMaxStake };
  }
  let raybetStake = 0;
  let stakeStake = 0;
  let stakeUSDT = null;
  let raybetCapped = false;
  if (mode === "fixed_raybet") {
    raybetStake = value;
    stakeStake = raybetStake * rbOdds / stOdds;
  } else if (mode === "fixed_stake") {
    if (!rate) {
      return { raybetStake: 0, stakeStake: 0, stakeUSDT: value, totalStake: 0, expectedReturn: 0, expectedProfit: 0, missingRate: true, raybetCapped: false, raybetMaxStake };
    }
    stakeUSDT = value;
    stakeStake = stakeUSDT * rate;
    raybetStake = stakeStake * stOdds / rbOdds;
  } else {
    raybetStake = value * (1 / rbOdds) / ((1 / rbOdds) + (1 / stOdds));
    stakeStake = value - raybetStake;
  }
  if (raybetMaxStake > 0 && raybetStake > raybetMaxStake) {
    raybetStake = raybetMaxStake;
    stakeStake = raybetStake * rbOdds / stOdds;
    stakeUSDT = null;
    raybetCapped = true;
  }
  if (stakeUSDT === null && rate) {
    stakeUSDT = stakeStake / rate;
  }
  const totalStake = raybetStake + stakeStake;
  const expectedReturn = Math.min(raybetStake * rbOdds, stakeStake * stOdds);
  return {
    raybetStake,
    stakeStake,
    stakeUSDT,
    totalStake,
    expectedReturn,
    expectedProfit: expectedReturn - totalStake,
    missingRate: !rate,
    raybetCapped,
    raybetMaxStake,
  };
}

function calculatorNumber(id) {
  const value = parseDecimalInput($(id)?.value);
  return Number.isFinite(value) ? value : 0;
}

function setCalculatorValue(id, value) {
  const input = $(id);
  if (!input || !Number.isFinite(value)) return;
  input.value = Math.max(0, value).toFixed(2);
}

function saveCalculatorInputs() {
  const keys = ["calcRaybetOdds", "calcRaybetStake", "calcStakeOdds", "calcStakeUSDT"];
  for (const key of keys) {
    window.localStorage.setItem(`scan.${key}`, $(key)?.value || "");
  }
  window.localStorage.setItem("scan.calculatorFixedSide", calculatorFixedSide);
}

function loadCalculatorInputs() {
  const keys = ["calcRaybetOdds", "calcRaybetStake", "calcStakeOdds", "calcStakeUSDT"];
  for (const key of keys) {
    const saved = window.localStorage.getItem(`scan.${key}`);
    if (saved !== null && $(key)) $(key).value = saved;
  }
}

function renderCalculatorResult(profitRate = null, expectedProfit = null, note = "") {
  const hasResult = Number.isFinite(profitRate) && Number.isFinite(expectedProfit);
  const resultClass = !hasResult ? "neutral" : expectedProfit >= 0 ? "positive" : "negative";
  const modeText = calculatorFixedSide === "raybet" ? "固定 Raybet" : "固定 Stake";
  $("calculatorResult").innerHTML = `
    <div class="calculator-result-grid ${resultClass}">
      <div class="primary-result">
        <span>利润率 · ${note ? text(note) : modeText}</span>
        <strong>${hasResult ? fmtPct(profitRate) : "-"}</strong>
      </div>
      <div class="primary-result">
        <span>预计利润</span>
        <strong>${hasResult ? fmtCNY(expectedProfit) : "-"}</strong>
      </div>
    </div>
  `;
}

function runCalculator(fixedSide = calculatorFixedSide) {
  calculatorFixedSide = fixedSide === "stake" ? "stake" : "raybet";
  const raybetOdds = calculatorNumber("calcRaybetOdds");
  let raybetStake = calculatorNumber("calcRaybetStake");
  const stakeOdds = calculatorNumber("calcStakeOdds");
  let stakeUSDT = calculatorNumber("calcStakeUSDT");
  const rate = exchangeRateValue();

  if (raybetOdds <= 1 || stakeOdds <= 1) {
    renderCalculatorResult(null, null, "赔率必须大于 1");
    return;
  }
  if (rate <= 0) {
    renderCalculatorResult(null, null, "缺少首页汇率");
    return;
  }

  let stakeCNY = stakeUSDT * rate;
  if (calculatorFixedSide === "raybet") {
    if (raybetStake <= 0) {
      renderCalculatorResult(null, null, "Raybet 金额必须大于 0");
      return;
    }
    stakeCNY = (raybetStake * raybetOdds) / stakeOdds;
    stakeUSDT = stakeCNY / rate;
    setCalculatorValue("calcStakeUSDT", stakeUSDT);
  } else {
    if (stakeUSDT <= 0) {
      renderCalculatorResult(null, null, "Stake 金额必须大于 0");
      return;
    }
    stakeCNY = stakeUSDT * rate;
    raybetStake = (stakeCNY * stakeOdds) / raybetOdds;
    setCalculatorValue("calcRaybetStake", raybetStake);
  }

  const totalStake = raybetStake + stakeCNY;
  const raybetReturn = raybetStake * raybetOdds;
  const stakeReturn = stakeCNY * stakeOdds;
  const expectedReturn = Math.min(raybetReturn, stakeReturn);
  const expectedProfit = expectedReturn - totalStake;
  const profitRate = totalStake > 0 ? (expectedProfit / totalStake) * 100 : 0;

  saveCalculatorInputs();
  renderCalculatorResult(profitRate, expectedProfit);
}

function openCalculator() {
  loadCalculatorInputs();
  $("calculatorModal").classList.remove("is-hidden");
  runCalculator();
}

function closeCalculator() {
  $("calculatorModal").classList.add("is-hidden");
}

function pct(part, whole) {
  const total = Number(whole || 0);
  if (!total) return "-";
  return `${((Number(part || 0) / total) * 100).toFixed(1)}%`;
}

function text(value, fallback = "-") {
  if (value === undefined || value === null || value === "") return fallback;
  return String(value).replace(/[&<>"']/g, (ch) => ({
    "&": "&amp;",
    "<": "&lt;",
    ">": "&gt;",
    "\"": "&quot;",
    "'": "&#39;",
  })[ch]);
}

function setClassByState(el, value, goodValues = []) {
  if (!el) return;
  const normalized = String(value || "").toLowerCase();
  if (goodValues.includes(normalized)) {
    el.className = "good";
  } else if (normalized.includes("error") || normalized.includes("unreachable") || normalized.includes("missing")) {
    el.className = "bad";
  } else {
    el.className = "warn";
  }
}

function renderChromeCDP(cdp = {}) {
  const state = cdp.status || "-";
  $("cdpState").textContent = state;
  setClassByState($("cdpState"), state, ["ready", "reachable"]);
  const browser = cdp.browser || "";
  const url = cdp.url || "";
  const detail = cdp.last_error || cdp.current_url || cdp.test_url || url || "未检测";
  $("cdpHint").textContent = [browser, detail].filter(Boolean).join(" · ");
}

function readyWatchItems(items) {
  return (items || []).filter((item) => item.scan_ready && item.raybet && item.stake);
}

function groupWatchByMatch(items) {
  const grouped = new Map();
  for (const item of readyWatchItems(items)) {
    const key = item.matched_event_id;
    if (!key) continue;
    if (!grouped.has(key)) grouped.set(key, []);
    grouped.get(key).push(item);
  }
  for (const group of grouped.values()) {
    group.sort((a, b) => [
      a.hedge_group_name || "",
      a.scope_instance_key || "",
      a.line_key || "",
      a.selection_key || "",
    ].join("|").localeCompare([
      b.hedge_group_name || "",
      b.scope_instance_key || "",
      b.line_key || "",
      b.selection_key || "",
    ].join("|")));
  }
  return grouped;
}

function renderStatus(status) {
  lastStatus = status || {};
  const runtime = status.scan_runtime || {};
  const state = runtime.state || (runtime.running ? "running" : "stopped");
  const interval = runtime.interval_seconds || 1;
  lastExchangeRate = status.exchange_rate || { status: "missing", usdt_cny_rate: 0 };
  const runtimeHint = `间隔 ${fmtNum(interval)} 秒 / ${fmtNum(runtime.watchlist_count)} 盘口 / 最近 ${fmtTime(runtime.last_round_at)}`;
  const statusExpanded = !runtime.running || scanStatusExpanded;

  $("scanStatusCard").classList.toggle("is-collapsed", !statusExpanded);
  $("scanStatusToggle").setAttribute("aria-expanded", statusExpanded ? "true" : "false");
  $("scanStatusToggleText").textContent = statusExpanded ? "折叠" : "展开";
  $("scanCompactState").textContent = state;
  $("scanCompactState").className = runtime.running ? "good" : "warn";
  $("scanCompactHint").textContent = runtimeHint;

  $("scanState").textContent = state;
  $("scanState").className = runtime.running ? "good" : "warn";
  $("scanRuntimeHint").textContent = runtimeHint;
  if (interval) $("scanInterval").value = interval;

  $("raybetState").textContent = status.raybet_wss || "-";
  setClassByState($("raybetState"), status.raybet_wss, ["subscribed", "connecting"]);
  $("stakeState").textContent = status.stake_api || "-";
  setClassByState($("stakeState"), status.stake_api, ["polling", "ready"]);
  $("statusOpportunityCount").textContent = fmtNum(status.opportunity_count);
  renderChromeCDP(status.chrome_cdp || {});
  const rate = exchangeRateValue();
  $("exchangeRateValue").textContent = rate ? `¥${rate.toFixed(4)}` : "-";
  $("exchangeRateValue").className = rate ? "good" : "warn";
  $("exchangeRateHint").textContent = rate
    ? `${text(lastExchangeRate.source || "-")} · ${text(lastExchangeRate.status || "-")} · ${fmtTime(lastExchangeRate.updated_at)}`
    : `${text(lastExchangeRate.status || "missing")} · ${text(lastExchangeRate.last_error || "请手动填写")}`;
  if (rate && !$("manualExchangeRate").value) {
    $("manualExchangeRate").value = rate.toFixed(4);
  }

  const raybetMatches = status.by_provider?.raybet?.matches || 0;
  const stakeMatches = status.by_provider?.stake?.matches || 0;
  const rawMatches = status.raw_match_count || 0;
  const matchedEvents = status.matched_event_count || 0;
  $("rawMatchCount").textContent = fmtNum(rawMatches);
  $("rawMatchHint").textContent = `Raybet ${fmtNum(raybetMatches)} / Stake ${fmtNum(stakeMatches)}`;
  $("matchedEventCount").textContent = fmtNum(matchedEvents);
  $("matchedEventHint").textContent = `匹配率 ${pct(matchedEvents, rawMatches)}`;
  $("assetState").textContent = status.assets_loaded
    ? (status.asset_ready_for_scan ? "已加载，可用于匹配" : "已加载，但不可扫描")
    : "未加载";
  $("assetGeneratedAt").textContent = status.asset_generated_at || "-";
  $("lastCollectAt").textContent = fmtTime(status.last_collect_at);
  $("lastRebuildAt").textContent = fmtTime(status.last_rebuild_at);

  const backend = status.ok ? "后端 OK" : "后端 ERROR";
  const error = status.last_error ? ` / ${status.last_error}` : "";
  if (Date.now() < alertSoundHealthUntil) {
    $("healthLine").innerHTML = alertSoundHealthHTML;
  } else {
    $("healthLine").innerHTML = `${text(backend)} / 数据库 ${text(status.db_path)}${text(error, "")}`;
  }
}

function leagueText(match) {
  if (!match) return "-";
  if (match.raybet_league && match.stake_league && match.raybet_league !== match.stake_league) {
    return `${match.raybet_league} / ${match.stake_league}`;
  }
  return match.raybet_league || match.stake_league || "-";
}

function teamsText(match) {
  return (match?.standard_team_names || []).join(" vs ") || "-";
}

function teamsTitleHTML(match) {
  const teams = match?.standard_team_names || [];
  if (teams.length < 2) return text(teamsText(match));
  return `
    <span class="team-vs-title">
      <span class="team-name team-a">${text(teams[0])}</span>
      <span class="team-separator">vs</span>
      <span class="team-name team-b">${text(teams[1])}</span>
    </span>
  `;
}

function scopeLineText(item) {
  const parts = [];
  if (item.scope_instance_key && item.scope_instance_key !== "none") parts.push(item.scope_instance_key);
  if (item.line_key && item.line_key !== "none") parts.push(item.line_key);
  return parts.join(" / ") || "全场";
}

function scopeOnlyText(item) {
  const scope = item?.scope_instance_key || "";
  if (!scope || scope === "none") return "全场";
  return scope;
}

function renderSizingOptions(selected) {
  return [
    ["total", "固定总额"],
    ["fixed_raybet", "固定 Raybet"],
    ["fixed_stake", "固定 Stake"],
  ].map(([value, label]) => `<option value="${value}" ${selected === value ? "selected" : ""}>${label}</option>`).join("");
}

function renderCalculationResults(opp, sizing) {
  const calc = calculateSizing(sizing.mode, sizing.amount, opp.raybet?.odds, opp.stake?.odds, opp.raybet);
  if (sizing.mode === "fixed_stake" && calc.missingRate) {
    return `
      <span class="calc-raybet">Raybet 投 缺少汇率</span>
      <span class="calc-stake">Stake 投 ${fmtUSDT(sizing.amount)}</span>
      <b class="calc-profit calc-profit-missing">预计利润 缺少汇率</b>
    `;
  }
  const profitClass = calc.expectedProfit >= 0 ? "calc-profit-positive" : "calc-profit-negative";
  return `
    <span class="calc-raybet">Raybet 投 ${fmtCNY(calc.raybetStake)}</span>
    <span class="calc-stake">${calc.stakeUSDT === null ? "Stake 投 缺少汇率" : `Stake 投 ${fmtUSDT(calc.stakeUSDT)}`}</span>
    <b class="calc-profit ${profitClass}">预计利润 ${fmtCNY(calc.expectedProfit)}</b>
  `;
}

function renderProfitSummary(opp, sizing) {
  const calc = calculateSizing(sizing.mode, sizing.amount, opp.raybet?.odds, opp.stake?.odds, opp.raybet);
  if (sizing.mode === "fixed_stake" && calc.missingRate) {
    return `<b class="calc-profit calc-profit-missing" data-profit-value>预计利润 缺少汇率</b>`;
  }
  const profitClass = calc.expectedProfit >= 0 ? "calc-profit-positive" : "calc-profit-negative";
  return `<b class="calc-profit ${profitClass}" data-profit-value>预计利润 ${fmtCNY(calc.expectedProfit)}</b>`;
}

function renderOpportunityCalculator(opp) {
  const sizing = sizingForOpportunity(opp.id);
  return `
    <div class="calc-control">
      <label>
        <span>计算方式</span>
        <select data-sizing-mode data-opportunity-id="${text(opp.id)}">
          ${renderSizingOptions(sizing.mode)}
        </select>
      </label>
      <label>
        <span data-amount-label>${text(amountLabelText(sizing.mode))}</span>
        <input data-sizing-amount data-opportunity-id="${text(opp.id)}" type="text" inputmode="decimal" pattern="[0-9]*\.?[0-9]*" value="${text(fmtInputAmount(sizing.amount))}" />
      </label>
    </div>
  `;
}

function splitDisplayMarket(market) {
  return String(market?.display_market || "")
    .split("/")
    .map((part) => part.trim())
    .filter(Boolean);
}

function cleanStandardMarketLabel(label) {
  return String(label || "").split("/").map((part) => part.trim()).filter(Boolean)[0] || "";
}

function marketTitle(market) {
  const parts = splitDisplayMarket(market);
  if (parts.length >= 3) return parts[1];
  if (parts.length >= 1) return parts[0];
  return cleanStandardMarketLabel(market?.standard_label) || market?.runtime_ref || "-";
}

function lineText(market) {
  const line = String(market?.line_key || "").trim();
  if (!line || line === "none") return "";
  return line;
}

function selectionText(market) {
  const base = market?.option_standard_team_name
    || market?.option_provider_team_name
    || market?.selection_key
    || "-";
  const line = lineText(market);
  if (!line || String(base).includes(line)) return base;
  return `${base} ${line}`;
}

function slugPart(value) {
  return String(value || "")
    .normalize("NFKD")
    .replace(/[\u0300-\u036f]/g, "")
    .toLowerCase()
    .replace(/&/g, " and ")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
}

function stakeSportSlug(gameType) {
  const normalized = String(gameType || "").toUpperCase();
  const slugs = {
    CS2: "counter-strike",
    LOL: "league-of-legends",
    DOTA2: "dota-2",
    VALORANT: "valorant",
  };
  return slugs[normalized] || slugPart(gameType);
}

function stakeDefaultCategorySlug(gameType) {
  const normalized = String(gameType || "").toUpperCase();
  if (["CS2", "LOL", "DOTA2", "VALORANT"].includes(normalized)) return "international-3";
  return "";
}

function stakeTournamentSlug(market, match) {
  return market?.provider_tournament_slug
    || match?.stake_tournament_slug
    || match?.stake_league_alias
    || slugPart(match?.stake_league || "");
}

function stakeLocatorHash(market) {
  const params = new URLSearchParams();
  if (market?.runtime_ref) params.set("market_ref", market.runtime_ref);
  if (market?.display_market) params.set("display_market", market.display_market);
  if (market?.raw_market_signature) params.set("market_signature", market.raw_market_signature);
  if (market?.raw_option_signature) params.set("option_signature", market.raw_option_signature);
  if (market?.selection_key) params.set("selection", market.selection_key);
  if (market?.option_provider_team_name) params.set("outcome", market.option_provider_team_name);
  if (Number(market?.odds || 0) > 1) params.set("odds", fmtOdds(market.odds));
  const value = params.toString();
  return value ? `scan-market=${value}` : "";
}

function marketLocatorParams(url, market, useHash = false) {
  if (!market) return url;
  try {
    const target = new URL(url);
    if (useHash) {
      target.hash = stakeLocatorHash(market);
      return target.toString();
    }
    if (market.runtime_ref) target.searchParams.set("market_ref", market.runtime_ref);
    if (market.provider_match_id) target.searchParams.set("match_id", market.provider_match_id);
    return target.toString();
  } catch (_) {
    return url;
  }
}

function stakeMarketURL(market, match) {
  const fixture = market?.provider_match_slug || match?.stake_fixture_slug || "";
  if (!fixture) return "";
  const directURL = market?.provider_url || match?.stake_url || "";
  if (directURL) return marketLocatorParams(directURL, market, true);
  const gameType = market?.game_type || match?.game_type;
  const sport = market?.provider_sport_slug || match?.stake_sport_slug || stakeSportSlug(gameType);
  const category = market?.provider_category_slug || match?.stake_category_slug || stakeDefaultCategorySlug(gameType);
  const tournament = stakeTournamentSlug(market, match);
  const parts = ["zh", "sports"];
  if (sport) parts.push(sport);
  if (category) parts.push(category);
  if (tournament) parts.push(tournament);
  parts.push(fixture);
  return marketLocatorParams(`https://stake.com/${parts.map(encodeURIComponent).join("/")}`, market, true);
}

function stakeBetSlipAPIURL(market) {
  const matchID = market?.provider_match_id || "";
  const runtimeRef = market?.runtime_ref || "";
  if (!matchID || !runtimeRef) return "";
  try {
    const target = new URL("/api/betslip/stake/open", window.location.origin);
    target.searchParams.set("provider_match_id", matchID);
    target.searchParams.set("runtime_ref", runtimeRef);
    if (Number(market.odds || 0) > 1) target.searchParams.set("odds", String(market.odds));
    return target.toString();
  } catch (_) {
    return "";
  }
}

function raybetBetSlipAPIURL(market) {
  const matchID = market?.provider_match_id || "";
  if (!matchID) return "";
  try {
    const target = new URL("/api/betslip/raybet/open", window.location.origin);
    target.searchParams.set("provider_match_id", matchID);
    if (market.runtime_ref) target.searchParams.set("runtime_ref", market.runtime_ref);
    if (Number(market.odds || 0) > 1) target.searchParams.set("odds", String(market.odds));
    return target.toString();
  } catch (_) {
    return "";
  }
}

function raybetMarketURL(market) {
  const matchID = market?.provider_match_id || "";
  if (!matchID) return "";
  try {
    const target = new URL(market?.provider_url || `https://www.ray003.com/match/${encodeURIComponent(matchID)}`);
    if (market.runtime_ref) target.searchParams.set("odds_id", market.runtime_ref);
    return target.toString();
  } catch (_) {
    return `https://www.ray003.com/match/${encodeURIComponent(matchID)}`;
  }
}

function marketURL(market, match) {
  const provider = String(market?.provider || "").toLowerCase();
  if (provider === "stake") return stakeMarketURL(market, match);
  if (provider === "raybet") return raybetMarketURL(market);
  return "";
}

function statusText(market) {
  if (!market) return "-";
  if (!market.available) return market.status ? `不可用 ${market.status}` : "不可用";
  return market.status ? `可用 ${market.status}` : "可用";
}

function renderMarketSide(label, market, className) {
  return `
    <div class="market-side ${className}">
      <div class="market-side-head">
        <b>${text(label)}</b>
        <strong>${fmtOdds(market?.odds)}</strong>
      </div>
      <div class="market-name">${text(marketTitle(market))}</div>
      <div class="market-selection">${text(selectionText(market))}</div>
      <div class="market-state ${market?.available ? "good" : "warn"}">${text(statusText(market))}</div>
    </div>
  `;
}

function providerStakeText(provider, calc, sizing) {
  if (provider === "raybet") {
    if (sizing.mode === "fixed_stake" && calc.missingRate) return "缺少汇率";
    return fmtCNYInteger(calc.raybetStake);
  }
  if (sizing.mode === "fixed_stake" && calc.missingRate) return fmtUSDT(sizing.amount);
  if (calc.stakeUSDT === null) return "缺少汇率";
  return fmtUSDT(calc.stakeUSDT);
}

function renderBetField(label, value, extraClass = "", attrs = "") {
  return `
    <div class="bet-field ${extraClass}">
      <span>${text(label)}</span>
      <strong ${attrs}>${text(value)}</strong>
    </div>
  `;
}

function renderStakeField(value, provider, market) {
  const limit = marketStakeLimitText(market);
  return `
    <div class="bet-field stake-field">
      <span>应投</span>
      <div class="stake-value">
        <strong data-provider-stake="${text(provider)}">${text(value)}</strong>
        ${limit ? `<small>${text(limit)}</small>` : ""}
      </div>
    </div>
  `;
}

function renderLinkedBetField(label, value, url, extraClass = "", apiURL = "") {
  const body = url
    ? `<a href="${text(url)}"${apiURL ? ` data-raybet-betslip="true" data-raybet-api="${text(apiURL)}" data-raybet-page="${text(url)}"` : ` target="_blank" rel="noopener noreferrer"`} title="打开对应比赛盘口">${text(value)}</a>`
    : `<strong>${text(value)}</strong>`;
  return `
    <div class="bet-field ${extraClass}">
      <span>${text(label)}</span>
      ${body}
    </div>
  `;
}

function isRaybetBetSlipURL(url) {
  try {
    const target = new URL(url, window.location.origin);
    return target.origin === window.location.origin && target.pathname === "/api/betslip/raybet/open";
  } catch (_) {
    return false;
  }
}

function raybetAPIURLWithBetAmount(link, apiURL) {
  const row = link?.closest?.(".opportunity-row");
  const id = row?.dataset?.opportunityId || "";
  const opp = findOpportunity(id);
  if (!row || !opp) return apiURL;
  const sizing = rowSizing(row);
  const calc = calculateSizing(sizing.mode, sizing.amount, opp.raybet?.odds, opp.stake?.odds, opp.raybet);
  const raybetStake = raybetIntegerStake(calc.raybetStake);
  if (!(raybetStake > 0)) return apiURL;
  try {
    const target = new URL(apiURL, window.location.origin);
    target.searchParams.set("bet_amount", String(raybetStake));
    return target.toString();
  } catch (_) {
    return apiURL;
  }
}

function stakeAPIURLWithBetAmount(link, apiURL) {
  const row = link?.closest?.(".opportunity-row");
  const id = row?.dataset?.opportunityId || "";
  const opp = findOpportunity(id);
  if (!row || !opp) return apiURL;
  const sizing = rowSizing(row);
  const calc = calculateSizing(sizing.mode, sizing.amount, opp.raybet?.odds, opp.stake?.odds, opp.raybet);
  if (!(calc.stakeUSDT > 0)) return apiURL;
  try {
    const target = new URL(apiURL, window.location.origin);
    target.searchParams.set("bet_amount", calc.stakeUSDT.toFixed(2));
    return target.toString();
  } catch (_) {
    return apiURL;
  }
}

function openFallbackBetPage(url) {
  if (!url) return false;
  try {
    const opened = window.open(url, "_blank", "noopener,noreferrer");
    return Boolean(opened);
  } catch (_) {
    return false;
  }
}

function fallbackBetPageHTML(provider, message, url) {
  const link = url ? ` / <a href="${text(url)}" target="_blank" rel="noopener noreferrer">打开官网页</a>` : "";
  return `<span class="warn">${text(provider)} 已打开官网页</span> / ${text(message)}${link}`;
}

async function openRaybetBetSlipFromLink(link) {
  const baseAPIURL = link?.dataset?.raybetApi || link?.href || "";
  const apiURL = raybetAPIURLWithBetAmount(link, baseAPIURL);
  if (!apiURL || commandInFlight) return;
  commandInFlight = true;
  const label = link.textContent || "Raybet 盘口";
  $("healthLine").innerHTML = `正在打开 Raybet 投注项 / ${text(label)}`;
  try {
    const res = await fetch(apiURL, {
      method: "POST",
      headers: { accept: "application/json", [scanCommandHeader]: "1" },
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok || data.ok === false) {
      const message = data.message || data.error || res.statusText || "Raybet 投注单打开失败";
      if (data.fallback_opened) {
        const pageURL = data.url || link?.dataset?.raybetPage || "";
        openFallbackBetPage(pageURL);
        $("healthLine").innerHTML = fallbackBetPageHTML("Raybet", message, pageURL);
        return;
      }
      $("healthLine").innerHTML = `<span class="bad">Raybet 打开失败</span> / ${text(message)}`;
      return;
    }
    const fillText = data.fill?.ok && !data.fill?.skipped ? ` / 已填金额 ${text(data.fill.input_value || data.fill.amount || "")}` : "";
    $("healthLine").innerHTML = `<span class="good">Raybet 已打开</span> / ${text(data.target?.scope_label || "")} ${text(data.target?.market || "")} ${text(data.target?.selection || "")}${fillText}`;
  } catch (err) {
    $("healthLine").innerHTML = `<span class="bad">Raybet 打开失败</span> / ${text(err.message)}`;
  } finally {
    commandInFlight = false;
  }
}

async function openStakeBetSlipFromLink(link) {
  const baseAPIURL = link?.dataset?.stakeApi || link?.href || "";
  const apiURL = stakeAPIURLWithBetAmount(link, baseAPIURL);
  if (!apiURL || commandInFlight) return;
  commandInFlight = true;
  const label = link.querySelector(".selection-field strong")?.textContent || "Stake 盘口";
  $("healthLine").innerHTML = `正在打开 Stake 投注项 / ${text(label)}`;
  try {
    const res = await fetch(apiURL, {
      method: "POST",
      headers: { accept: "application/json", [scanCommandHeader]: "1" },
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok || data.ok === false) {
      const message = data.message || data.error || res.statusText || "Stake 投注单打开失败";
      if (data.fallback_opened) {
        const pageURL = data.url || link?.dataset?.stakePage || "";
        openFallbackBetPage(pageURL);
        $("healthLine").innerHTML = fallbackBetPageHTML("Stake", message, pageURL);
        return;
      }
      $("healthLine").innerHTML = `<span class="bad">Stake 打开失败</span> / ${text(message)}`;
      return;
    }
    const fillText = data.fill?.ok && !data.fill?.skipped ? ` / 已填金额 ${text(data.fill.input_value || data.fill.amount || "")} USDT` : "";
    $("healthLine").innerHTML = `<span class="good">Stake 已打开</span> / ${text(data.target?.market || "")} ${text(data.target?.selection || "")}${fillText}`;
  } catch (err) {
    $("healthLine").innerHTML = `<span class="bad">Stake 打开失败</span> / ${text(err.message)}`;
  } finally {
    commandInFlight = false;
  }
}

function renderProviderBetCard(label, market, className, opp, stakeText, match) {
  if (!market) return "";
  const provider = label.toLowerCase();
  const url = marketURL(market, match);
  const raybetAPIURL = provider === "raybet" ? raybetBetSlipAPIURL(market) : "";
  const stakeAPIURL = provider === "stake" ? stakeBetSlipAPIURL(market) : "";
  const isStakeLink = provider === "stake" && stakeAPIURL;
  const tag = isStakeLink ? "a" : "div";
  const linkAttrs = isStakeLink
    ? ` href="${text(stakeAPIURL)}" data-stake-betslip="true" data-stake-api="${text(stakeAPIURL)}" data-stake-page="${text(url)}" title="打开并点击 Stake 对应赔率"`
    : "";
  const selectionField = isStakeLink
    ? renderBetField("投注项", selectionText(market), "selection-field")
    : renderLinkedBetField("投注项", selectionText(market), url, "selection-field", raybetAPIURL);
  return `
    <${tag} class="provider-bet-card ${className} ${isStakeLink ? "provider-bet-link" : ""}"${linkAttrs}>
      <div class="provider-bet-head"><b>${text(label)}</b></div>
      ${renderBetField("作用域", scopeOnlyText(market || opp))}
      ${renderBetField("盘口", marketTitle(market))}
      ${selectionField}
      ${renderBetField("赔率", fmtOdds(market?.odds), "odds-field")}
      ${renderStakeField(stakeText, provider, market)}
    </${tag}>
  `;
}

function renderHedgeItem(item) {
  return `
    <div class="hedge-row">
      <div class="hedge-summary">
        <strong>${text(item.hedge_group_name)}</strong>
        <span>${text(scopeLineText(item))}</span>
      </div>
      <div class="market-sides">
        ${renderMarketSide("Raybet", item.raybet, "raybet-side")}
        ${renderMarketSide("Stake", item.stake, "stake-side")}
      </div>
    </div>
  `;
}

function renderHedgeDetails(items) {
  if (!items.length) return `<div class="hedge-empty">暂无命中标准对冲盘口</div>`;
  return `<div class="hedge-details">${items.map(renderHedgeItem).join("")}</div>`;
}

function renderMatches(matches, watchByMatch) {
  const items = matches || [];
  $("matchListCount").textContent = fmtNum(items.length);
  $("matchList").innerHTML = items.length ? items.map((match) => {
    const hedges = watchByMatch.get(match.id) || [];
    const expanded = expandedMatches.has(match.id);
    return `
    <article class="match-row ${expanded ? "is-open" : ""}">
      <div class="match-top">
        <div class="match-main">
          <span>${text(match.game_type)}</span>
          <strong>${text(teamsText(match))}</strong>
        </div>
        <div class="match-actions">
          <span class="hedge-count">${fmtNum(hedges.length)} 对冲盘口</span>
          <button class="toggle-hedges" type="button" data-toggle-match="${text(match.id)}" aria-expanded="${expanded ? "true" : "false"}">${expanded ? "收起" : "查看盘口"}</button>
        </div>
      </div>
      <div class="match-providers">
        <div><b>Raybet</b><span>${text(match.raybet_match_name)}</span></div>
        <div><b>Stake</b><span>${text(match.stake_match_name)}</span></div>
      </div>
      <div class="match-meta">
        <span>${text(leagueText(match))}</span>
        <span>开赛 ${text(fmtTime(match.raybet_start_time))}</span>
        <span>时间差 ${fmtNum(match.time_diff_minutes)} 分钟</span>
        <span>${text(match.order_relation)}</span>
        <span class="${match.risk === "ok" ? "good" : "warn"}">${text(match.risk)}</span>
      </div>
      ${expanded ? renderHedgeDetails(hedges) : ""}
    </article>`;
  }).join("") : `<div class="empty">当前没有标准化匹配比赛。</div>`;

  document.querySelectorAll("[data-toggle-match]").forEach((button) => {
    button.addEventListener("click", () => {
      const id = button.getAttribute("data-toggle-match");
      if (expandedMatches.has(id)) expandedMatches.delete(id);
      else expandedMatches.add(id);
      renderMatches(lastMatches, lastWatchByMatch);
    });
  });
}

function renderOpportunities(items, scanRunning = true) {
  lastScanRunning = scanRunning;
  if (!scanRunning) {
    lastOpportunities = [];
    resetOpportunitySeenAt();
    resetOpportunityNotificationTracking();
    $("opportunityCount").textContent = "0";
    $("statusOpportunityCount").textContent = "0";
    $("opportunityFilterHint").textContent = `扫描启动后显示 edge ≥ ${edgeFilterValue().toFixed(2)}% 的当前盘口`;
    $("opportunityList").innerHTML = `<div class="empty">扫描未启动，开始扫描后显示打水列表。</div>`;
    return;
  }
  reconcileOpportunitySeen(items || []);
  const opportunities = sortOpportunitiesBySeen(items || []);
  notifyNewOpportunities(opportunities);
  lastOpportunities = opportunities;
  $("opportunityCount").textContent = fmtNum(opportunities.length);
  $("statusOpportunityCount").textContent = fmtNum(opportunities.length);
  $("opportunityFilterHint").textContent = `显示 edge ≥ ${edgeFilterValue().toFixed(2)}% 的当前盘口，金额在每条盘口下方单独计算`;
  $("opportunityList").innerHTML = opportunities.length ? opportunities.map((opp) => {
    const match = lastMatchById.get(opp.matched_event_id);
    const edgeClass = Number(opp.edge_pct || 0) >= 0 ? "positive" : "negative";
    const sizing = sizingForOpportunity(opp.id);
    const calc = calculateSizing(sizing.mode, sizing.amount, opp.raybet?.odds, opp.stake?.odds, opp.raybet);
    return `
      <article class="opportunity-row ${edgeClass}" data-opportunity-id="${text(opp.id)}">
        <div class="opportunity-top">
          <div class="opportunity-signal">
            <div class="opportunity-edge-line">
              <b>${fmtPct(opp.edge_pct)}</b>
              <span>已出现 ${text(opportunityAgeText(opp))}</span>
            </div>
            <div class="signal-subline">
              <div class="signal-profit" data-calc-results>${renderProfitSummary(opp, sizing)}</div>
              ${renderStartWarning(match)}
            </div>
          </div>
          <div class="opportunity-title">
            <span>${text(opp.game_type)} · ${text(leagueText(match))}</span>
            <strong>${teamsTitleHTML(match)}</strong>
          </div>
          <div class="opportunity-money">
            ${renderOpportunityCalculator(opp)}
          </div>
        </div>
        <div class="provider-stack">
          ${renderProviderBetCard("Raybet", opp.raybet, "raybet-side", opp, providerStakeText("raybet", calc, sizing), match)}
          ${renderProviderBetCard("Stake", opp.stake, "stake-side", opp, providerStakeText("stake", calc, sizing), match)}
        </div>
      </article>
    `;
  }).join("") : `<div class="empty">当前没有符合条件的打水机会。</div>`;
}

function findOpportunity(id) {
  return lastOpportunities.find((opp) => opp.id === id);
}

function rowSizing(row) {
  const id = row?.dataset?.opportunityId || "";
  const fallback = sizingForOpportunity(id);
  const mode = row.querySelector("[data-sizing-mode]")?.value || fallback.mode;
  const rawAmount = parseDecimalInput(row.querySelector("[data-sizing-amount]")?.value);
  return {
    mode: validSizingMode(mode) ? mode : fallback.mode,
    amount: Number.isFinite(rawAmount) && rawAmount > 0 ? rawAmount : fallback.amount,
  };
}

function updateCalculationRow(row) {
  const id = row?.dataset?.opportunityId || "";
  const opp = findOpportunity(id);
  if (!opp || !row) return;
  const sizing = rowSizing(row);
  saveOpportunitySizing(id, sizing);
  const label = row.querySelector("[data-amount-label]");
  if (label) label.textContent = amountLabelText(sizing.mode);
  const calc = calculateSizing(sizing.mode, sizing.amount, opp.raybet?.odds, opp.stake?.odds, opp.raybet);
  const profitTarget = row.querySelector("[data-calc-results]");
  if (profitTarget) profitTarget.innerHTML = renderProfitSummary(opp, sizing);
  const raybetStake = row.querySelector("[data-provider-stake='raybet']");
  if (raybetStake) raybetStake.textContent = providerStakeText("raybet", calc, sizing);
  const stakeStake = row.querySelector("[data-provider-stake='stake']");
  if (stakeStake) stakeStake.textContent = providerStakeText("stake", calc, sizing);
}

function logDataText(data) {
  if (!data) return "";
  return Object.entries(data)
    .filter(([, value]) => value !== undefined && value !== null && value !== "")
    .slice(0, 8)
    .map(([key, value]) => `${key}=${value}`)
    .join(" / ");
}

function renderLogs(items) {
  scanLogs = (items || []).slice(-200);
  $("scanLogCount").textContent = fmtNum(scanLogs.length);
  const latest = scanLogs[scanLogs.length - 1];
  $("scanLogList").innerHTML = latest ? `
    <div class="scan-log-row ${text(latest.level)}">
      <time>${text(fmtTime(latest.at))}</time>
      <b>${text(latest.level)}</b>
      <span>${text(latest.type)}</span>
      <strong>${text(latest.message)}</strong>
      <small>${text(logDataText(latest.data), "")}</small>
    </div>
  ` : `<div class="empty">暂无扫描日志</div>`;
}

function appendScanLog(log) {
  if (!log || !log.id) return;
  if (scanLogs.some((item) => item.id === log.id)) return;
  scanLogs.push(log);
  if (scanLogs.length > 200) scanLogs = scanLogs.slice(-200);
  renderLogs(scanLogs);
}

async function refresh() {
  if (refreshInFlight || commandInFlight) return;
  refreshInFlight = true;
  try {
    const [status, matches, watchlist, opportunities, logs] = await Promise.all([
      api("/api/status"),
      api("/api/matches"),
      api("/api/watchlist"),
      api(opportunitiesPath()),
      api("/api/scan/logs?limit=200"),
    ]);
    lastMatches = matches.matches || [];
    lastMatchById = new Map(lastMatches.map((match) => [match.id, match]));
	lastWatchByMatch = groupWatchByMatch(watchlist.watchlist || []);
	renderStatus(status);
	renderMatches(lastMatches, lastWatchByMatch);
	renderOpportunities(opportunities.opportunities || [], status.scan_runtime?.running === true);
	renderLogs(logs.logs || []);
  } catch (err) {
    $("healthLine").innerHTML = `<span class="bad">读取失败</span> / ${text(err.message)}`;
  } finally {
    refreshInFlight = false;
  }
}

async function collectAndRebuild() {
  if (commandInFlight) return;
  const collectButton = $("collectRebuild");
  const refreshButton = $("refresh");
  commandInFlight = true;
  collectButton.disabled = true;
  refreshButton.disabled = true;
  collectButton.textContent = "采集中";
  try {
    $("healthLine").innerHTML = "正在采集当前未开赛比赛";
    await api("/api/collect", { method: "POST" });
    collectButton.textContent = "重建中";
    $("healthLine").innerHTML = "采集完成，正在重建匹配和标准盘口";
    await api("/api/scan/rebuild", { method: "POST" });
    collectButton.textContent = "刷新中";
    commandInFlight = false;
    await refresh();
    commandInFlight = true;
  } catch (err) {
    $("healthLine").innerHTML = `<span class="bad">采集失败</span> / ${text(err.message)}`;
  } finally {
    collectButton.textContent = "采集并重建";
    collectButton.disabled = false;
    refreshButton.disabled = false;
    commandInFlight = false;
  }
}

async function startScan() {
  if (commandInFlight) return;
  const interval = Math.max(1, Number($("scanInterval").value || 1));
  unlockOpportunitySound().catch(() => {});
  commandInFlight = true;
  $("startScan").disabled = true;
  try {
    await postJSON("/api/scan/start", { interval_seconds: interval });
    scanStatusExpanded = false;
    window.localStorage.setItem("scan.statusExpanded", "false");
    resetOpportunitySeenAt();
    armOpportunityNotificationFromEmpty();
    await refresh();
  } catch (err) {
    $("healthLine").innerHTML = `<span class="bad">启动扫描失败</span> / ${text(err.message)}`;
  } finally {
    $("startScan").disabled = false;
    commandInFlight = false;
  }
}

async function stopScan() {
  if (commandInFlight) return;
  commandInFlight = true;
  $("stopScan").disabled = true;
  try {
    await postJSON("/api/scan/stop");
    await refresh();
  } catch (err) {
    $("healthLine").innerHTML = `<span class="bad">停止扫描失败</span> / ${text(err.message)}`;
  } finally {
    $("stopScan").disabled = false;
    commandInFlight = false;
  }
}

async function testAlertSound() {
  try {
    await unlockOpportunitySound();
  } catch (_) {}
  const ok = await playOpportunitySound(true);
  showAlertSoundHealth(ok
    ? `<span class="good">提示音已播放</span> / 新机会出现时会自动播放`
    : `<span class="bad">提示音被浏览器拦截</span> / 请再点一次测试提示音`);
}

async function saveManualExchangeRate() {
  const rate = Number($("manualExchangeRate").value || 0);
  if (!Number.isFinite(rate) || rate <= 0) {
    $("healthLine").innerHTML = `<span class="bad">汇率无效</span> / 请输入大于 0 的 USDT/CNY`;
    return;
  }
  try {
    const res = await postJSON("/api/exchange-rate/manual", { usdt_cny_rate: rate });
    renderStatus(res.status || {});
    renderOpportunities(lastOpportunities, lastScanRunning);
  } catch (err) {
    $("healthLine").innerHTML = `<span class="bad">保存汇率失败</span> / ${text(err.message)}`;
  }
}

async function refreshExchangeRate() {
  try {
    const res = await postJSON("/api/exchange-rate/refresh", {});
    renderStatus(res.status || {});
    renderOpportunities(lastOpportunities, lastScanRunning);
    if (res.ok === false) {
      $("healthLine").innerHTML = `<span class="warn">汇率刷新失败</span> / ${text(res.exchange_rate?.last_error || "请手动填写")}`;
    }
  } catch (err) {
    $("healthLine").innerHTML = `<span class="bad">刷新汇率失败</span> / ${text(err.message)}`;
  }
}

async function checkChromeCDP() {
  $("cdpState").textContent = "checking";
  $("cdpState").className = "warn";
  $("cdpHint").textContent = "正在创建 Chrome 标签页并测试导航";
  try {
    const res = await postJSON("/api/betslip/cdp/check", {});
    renderChromeCDP(res.chrome_cdp || {});
    if (res.status) {
      const merged = { ...res.status, chrome_cdp: res.chrome_cdp || res.status.chrome_cdp };
      renderStatus(merged);
    }
    if (!res.ok) {
      $("healthLine").innerHTML = `<span class="bad">CDP 检测失败</span> / ${text(res.chrome_cdp?.last_error || "请确认 Chrome 用 --remote-debugging-port=9222 启动")}`;
    } else {
      $("healthLine").innerHTML = `<span class="good">CDP 正常</span> / 已确认 Chrome 可被后端控制并导航`;
    }
  } catch (err) {
    $("cdpState").textContent = "error";
    $("cdpState").className = "bad";
    $("cdpHint").textContent = err.message;
    $("healthLine").innerHTML = `<span class="bad">CDP 检测失败</span> / ${text(err.message)}`;
  }
}

async function startChromeCDP() {
  $("cdpState").textContent = "starting";
  $("cdpState").className = "warn";
  $("cdpHint").textContent = "正在启动带 9222 调试端口的 Chrome";
  try {
    const res = await postJSON("/api/betslip/cdp/start", {});
    renderChromeCDP(res.chrome_cdp || {});
    if (res.status) {
      const merged = { ...res.status, chrome_cdp: res.chrome_cdp || res.status.chrome_cdp };
      renderStatus(merged);
    }
    if (!res.ok) {
      $("healthLine").innerHTML = `<span class="bad">Chrome 启动后未就绪</span> / ${text(res.start?.last_error || res.chrome_cdp?.last_error || "请稍后再检测 CDP")}`;
    } else {
      $("healthLine").innerHTML = `<span class="good">Chrome CDP 已启动</span> / ${text(res.start?.message || "可以打开盘口投注单")}`;
    }
  } catch (err) {
    $("cdpState").textContent = "error";
    $("cdpState").className = "bad";
    $("cdpHint").textContent = err.message;
    $("healthLine").innerHTML = `<span class="bad">启动 Chrome 失败</span> / ${text(err.message)}`;
  }
}

function setPage(page) {
  const isData = page === "data";
  $("scanPage").classList.toggle("is-hidden", isData);
  $("dataPage").classList.toggle("is-hidden", !isData);
  $("navScan").classList.toggle("is-active", !isData);
  $("navData").classList.toggle("is-active", isData);
  if (location.hash !== `#${page}`) {
    history.replaceState(null, "", `#${page}`);
  }
}

function scheduleRefresh() {
  if (refreshTimer) return;
  refreshTimer = setTimeout(() => {
    refreshTimer = null;
    refresh();
  }, 1200);
}

function connectEvents() {
  const events = new EventSource("/api/events");
  events.onmessage = (event) => {
    try {
      const message = JSON.parse(event.data);
      if (message.type === "scan_log") {
        appendScanLog(message.payload);
      }
      if (["scan", "scan_prune", "market_discard", "opportunities", "odds"].includes(message.type)) {
        scheduleRefresh();
      }
    } catch (_) {
      scheduleRefresh();
    }
  };
  events.onerror = () => scheduleRefresh();
}

$("navScan").addEventListener("click", () => setPage("scan"));
$("navData").addEventListener("click", () => setPage("data"));
$("collectRebuild").addEventListener("click", collectAndRebuild);
$("refresh").addEventListener("click", refresh);
$("openCalculator").addEventListener("click", openCalculator);
$("closeCalculator").addEventListener("click", closeCalculator);
$("calcRaybetStake").addEventListener("input", () => runCalculator("raybet"));
$("calcStakeUSDT").addEventListener("input", () => runCalculator("stake"));
for (const calculatorInputId of ["calcRaybetOdds", "calcStakeOdds"]) {
  $(calculatorInputId).addEventListener("input", () => runCalculator(calculatorFixedSide));
}
$("calculatorModal").addEventListener("click", (event) => {
  if (event.target.id === "calculatorModal") closeCalculator();
});
document.addEventListener("keydown", (event) => {
  if (event.key === "Escape" && !$("calculatorModal").classList.contains("is-hidden")) closeCalculator();
});
$("startScan").addEventListener("click", startScan);
$("stopScan").addEventListener("click", stopScan);
$("testAlertSound").addEventListener("click", testAlertSound);
$("saveExchangeRate").addEventListener("click", saveManualExchangeRate);
$("refreshExchangeRate").addEventListener("click", refreshExchangeRate);
$("startCDP").addEventListener("click", startChromeCDP);
$("checkCDP").addEventListener("click", checkChromeCDP);
$("scanStatusToggle").addEventListener("click", () => {
  const runtime = lastStatus?.scan_runtime || {};
  if (!runtime.running) return;
  scanStatusExpanded = !scanStatusExpanded;
  window.localStorage.setItem("scan.statusExpanded", scanStatusExpanded ? "true" : "false");
  renderStatus(lastStatus || {});
});
$("edgeFilter").addEventListener("change", () => {
  window.localStorage.setItem("scan.edgeFilter", $("edgeFilter").value || "0");
  resetOpportunityNotificationTracking();
  refresh();
});
$("opportunityList").addEventListener("change", (event) => {
  if (!event.target.matches("[data-sizing-mode], [data-sizing-amount]")) return;
  updateCalculationRow(event.target.closest(".opportunity-row"));
});
$("opportunityList").addEventListener("input", (event) => {
  if (!event.target.matches("[data-sizing-amount]")) return;
  updateCalculationRow(event.target.closest(".opportunity-row"));
});
document.addEventListener("click", (event) => {
  const stakeLink = event.target.closest?.("a[data-stake-betslip]");
  if (stakeLink) {
    event.preventDefault();
    openStakeBetSlipFromLink(stakeLink);
    return;
  }
  const link = event.target.closest?.("a[data-raybet-betslip]");
  if (!link) return;
  event.preventDefault();
  openRaybetBetSlipFromLink(link);
});
document.addEventListener("pointerdown", primeOpportunitySound, { once: true, passive: true });
document.addEventListener("keydown", primeOpportunitySound, { once: true });
setPage(location.hash === "#data" ? "data" : "scan");
connectEvents();
refresh();
setInterval(scheduleRefresh, 5000);
