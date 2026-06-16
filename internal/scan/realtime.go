package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type EventHub struct {
	mu      sync.Mutex
	clients map[chan []byte]bool
}

func NewEventHub() *EventHub {
	return &EventHub{clients: map[chan []byte]bool{}}
}

func (h *EventHub) Subscribe() chan []byte {
	ch := make(chan []byte, 16)
	h.mu.Lock()
	h.clients[ch] = true
	h.mu.Unlock()
	return ch
}

func (h *EventHub) Unsubscribe(ch chan []byte) {
	h.mu.Lock()
	delete(h.clients, ch)
	close(ch)
	h.mu.Unlock()
}

func (h *EventHub) Publish(kind string, payload any) {
	body, _ := json.Marshal(map[string]any{"type": kind, "payload": payload, "at": time.Now().Format(time.RFC3339)})
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.clients {
		select {
		case ch <- body:
		default:
		}
	}
}

type RaybetWSSClient struct {
	cfg                 Config
	onOdds              func(RawMarket)
	onEvent             func(OddsUpdateEvent)
	mu                  sync.Mutex
	cancel              context.CancelFunc
	conn                *websocket.Conn
	status              string
	watch               []WatchItem
	lastMessageAt       time.Time
	totalMessages       int64
	publishOddsMessages int64
	publishOddsRecords  int64
	watchlistHitRecords int64
	changedRecords      int64
	lastPublishOddsAt   time.Time
	lastPublishSample   []RaybetWSSOddsSample
	lastWatchOdds       map[string]float64
}

func NewRaybetWSSClient(cfg Config, onOdds func(RawMarket), onEvent func(OddsUpdateEvent)) *RaybetWSSClient {
	status := "not_configured"
	if cfg.RaybetWSSURL != "" {
		status = "idle"
	}
	return &RaybetWSSClient{cfg: cfg, onOdds: onOdds, onEvent: onEvent, status: status}
}

func (c *RaybetWSSClient) Status() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

func (c *RaybetWSSClient) LastMessageAt() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastMessageAt
}

func (c *RaybetWSSClient) Stats() RaybetWSSStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return RaybetWSSStats{
		TotalMessages:       c.totalMessages,
		PublishOddsMessages: c.publishOddsMessages,
		PublishOddsRecords:  c.publishOddsRecords,
		WatchlistHitRecords: c.watchlistHitRecords,
		ChangedRecords:      c.changedRecords,
		LastPublishOddsAt:   c.lastPublishOddsAt,
		LastPublishSample:   append([]RaybetWSSOddsSample(nil), c.lastPublishSample...),
	}
}

func (c *RaybetWSSClient) UpdateWatchlist(watch []WatchItem) {
	if c.cfg.RaybetWSSURL == "" {
		c.mu.Lock()
		c.watch = watch
		c.seedLastWatchOddsLocked(watch)
		c.status = "not_configured"
		c.mu.Unlock()
		return
	}
	if !hasRaybetWatch(watch) {
		c.Stop()
		c.mu.Lock()
		c.watch = watch
		c.seedLastWatchOddsLocked(watch)
		c.status = "idle"
		c.mu.Unlock()
		return
	}
	c.mu.Lock()
	c.watch = watch
	c.seedLastWatchOddsLocked(watch)
	c.mu.Unlock()
	c.Stop()
	ctx, cancel := context.WithCancel(context.Background())
	c.mu.Lock()
	c.cancel = cancel
	c.status = "connecting"
	c.mu.Unlock()
	go c.run(ctx)
}

func (c *RaybetWSSClient) Stop() {
	c.mu.Lock()
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
	if c.cfg.RaybetWSSURL != "" {
		c.status = "stopped"
	}
	c.mu.Unlock()
}

func (c *RaybetWSSClient) run(ctx context.Context) {
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		c.setStatus("connecting")
		err := c.runOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			c.setStatus("error: " + err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (c *RaybetWSSClient) runOnce(ctx context.Context) error {
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, c.cfg.RaybetWSSURL, nil)
	if err != nil {
		return err
	}
	defer conn.Close()
	c.mu.Lock()
	c.conn = conn
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.conn == conn {
			c.conn = nil
		}
		c.mu.Unlock()
	}()
	c.setStatus("connected")
	if err := conn.WriteMessage(websocket.TextMessage, raybetHandshakeMessage()); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		_, body, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		c.markMessage()
		if bytes.Equal(body, []byte("#1")) {
			if err := conn.WriteMessage(websocket.TextMessage, []byte("#2")); err != nil {
				return err
			}
			continue
		}
		if raybetMessageRID(body) == 1 {
			if err := conn.WriteMessage(websocket.TextMessage, raybetSubscribeMatchMessage()); err != nil {
				return err
			}
			continue
		}
		if raybetMessageRID(body) == 2 {
			c.setStatus("subscribed")
			continue
		}
		for _, market := range c.parseRaybetMessage(body) {
			if c.onOdds != nil {
				c.onOdds(market)
			}
		}
	}
}

func (c *RaybetWSSClient) setStatus(status string) {
	c.mu.Lock()
	c.status = status
	c.mu.Unlock()
}

func (c *RaybetWSSClient) markMessage() {
	c.mu.Lock()
	c.totalMessages++
	c.lastMessageAt = time.Now()
	c.mu.Unlock()
}

func (c *RaybetWSSClient) seedLastWatchOddsLocked(watch []WatchItem) {
	c.lastWatchOdds = map[string]float64{}
	for _, item := range watch {
		if item.Raybet == nil {
			continue
		}
		key := item.Raybet.ProviderMatchID + "::" + item.Raybet.RuntimeRef
		c.lastWatchOdds[key] = item.Raybet.Odds
	}
}

func hasRaybetWatch(watch []WatchItem) bool {
	for _, item := range watch {
		if item.Raybet != nil {
			return true
		}
	}
	return false
}

func raybetHandshakeMessage() []byte {
	return []byte(`{"event":"#handshake","data":{"authToken":null},"cid":1}`)
}

func raybetSubscribeMatchMessage() []byte {
	return []byte(`{"event":"#subscribe","data":{"channel":"match"},"cid":2}`)
}

func raybetMessageRID(body []byte) int {
	var msg struct {
		RID int `json:"rid"`
	}
	if err := json.Unmarshal(body, &msg); err != nil {
		return 0
	}
	return msg.RID
}

func (c *RaybetWSSClient) parseRaybetMessage(body []byte) []RawMarket {
	var envelope struct {
		Event string `json:"event"`
		Data  struct {
			Channel string `json:"channel"`
			Data    struct {
				Source string           `json:"source"`
				Odds   []map[string]any `json:"odds"`
			} `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil
	}
	if envelope.Event != "#publish" || envelope.Data.Channel != "match" || envelope.Data.Data.Source != "odds" {
		return nil
	}
	records := envelope.Data.Data.Odds
	c.mu.Lock()
	watch := append([]WatchItem(nil), c.watch...)
	if c.lastWatchOdds == nil {
		c.seedLastWatchOddsLocked(watch)
	}
	c.mu.Unlock()
	byRef := map[string]RawMarket{}
	for _, item := range watch {
		if item.Raybet != nil {
			byRef[item.Raybet.ProviderMatchID+"::"+item.Raybet.RuntimeRef] = *item.Raybet
		}
	}
	var out []RawMarket
	var sample []RaybetWSSOddsSample
	var events []OddsUpdateEvent
	var hitCount int64
	var changedCount int64
	for _, record := range records {
		matchID := firstNonEmpty(textAny(record["match_id"]), textAny(record["matchId"]))
		ref := firstNonEmpty(textAny(record["odds_id"]), textAny(record["oddsId"]), textAny(record["id"]))
		key := matchID + "::" + ref
		status := textAny(record["status"])
		lastUpdate := textAny(record["last_update"])
		minStake, maxStake := raybetBetLimits(record)
		base, hit := byRef[key]
		parsedOdds := raybetWSSDecimalOdds(record, base)
		odds := parsedOdds.Odds
		previousOdds := 0.0
		changed := false
		if hit {
			hitCount++
			c.mu.Lock()
			previous, known := c.lastWatchOdds[key]
			previousOdds = previous
			if parsedOdds.OK && (!known || previous != odds) {
				changed = true
				changedCount++
			}
			if parsedOdds.OK {
				c.lastWatchOdds[key] = odds
			}
			c.mu.Unlock()
		}
		if len(sample) < 20 {
			sample = append(sample, RaybetWSSOddsSample{
				MatchID:      matchID,
				OddsID:       ref,
				Odds:         odds,
				Status:       status,
				LastUpdate:   lastUpdate,
				WatchlistHit: hit,
				Changed:      changed,
			})
		}
		unavailable := parsedOdds.Invalid || (status != "" && !isAvailableStatus(status))
		if hit {
			if changed || unavailable {
				events = append(events, OddsUpdateEvent{
					Provider:        "raybet",
					Source:          "wss",
					ProviderMatchID: matchID,
					RuntimeRef:      ref,
					Odds:            odds,
					PreviousOdds:    previousOdds,
					Status:          status,
					LastUpdate:      lastUpdate,
					WatchlistHit:    true,
					Changed:         changed,
					ReceivedAt:      time.Now(),
				})
			}
			if parsedOdds.OK {
				base.Odds = odds
			}
			if status != "" {
				base.Status = status
				base.Available = isAvailableStatus(status)
			}
			if lastUpdate != "" {
				base.LastUpdate = lastUpdate
			}
			if minStake > 0 {
				base.MinStake = minStake
			}
			if maxStake > 0 {
				base.MaxStake = maxStake
			}
			if base.LimitCurrency == "" {
				base.LimitCurrency = raybetLimitCurrency(base.MinStake, base.MaxStake)
			}
			base.Available = base.Available && isValidDecimalOdds(base.Odds)
			base.UpdatedAt = time.Now()
			if changed && !unavailable {
				out = append(out, base)
			}
		}
	}
	c.recordPublishOdds(len(records), hitCount, changedCount, sample)
	if c.onEvent != nil {
		for _, event := range events {
			c.onEvent(event)
		}
	}
	return out
}

type raybetWSSOddsValue struct {
	Odds    float64
	OK      bool
	Invalid bool
}

func raybetWSSDecimalOdds(record map[string]any, base RawMarket) raybetWSSOddsValue {
	var invalid bool
	for _, key := range []string{"price", "decimal_odds", "decimalOdds", "odds_price", "oddsPrice", "bet_odds", "betOdds"} {
		candidate := raybetWSSCandidateOdds(record[key], base)
		if candidate.OK {
			return candidate
		}
		invalid = invalid || candidate.Invalid
	}
	candidate := raybetWSSCandidateOdds(record["odds"], base)
	if candidate.OK {
		return candidate
	}
	candidate.Invalid = candidate.Invalid || invalid
	return candidate
}

func raybetWSSCandidateOdds(raw any, base RawMarket) raybetWSSOddsValue {
	if textAny(raw) == "" {
		return raybetWSSOddsValue{}
	}
	odds := asFloat(raw)
	if !isValidDecimalOdds(odds) {
		return raybetWSSOddsValue{Odds: odds, Invalid: true}
	}
	if raybetWSSValueLooksLikeLine(odds, base) {
		return raybetWSSOddsValue{Odds: odds}
	}
	return raybetWSSOddsValue{Odds: odds, OK: true}
}

func raybetWSSValueLooksLikeLine(odds float64, base RawMarket) bool {
	line, ok := parseLineKey(base.LineKey)
	if !ok {
		return false
	}
	return math.Abs(math.Abs(odds)-math.Abs(line)) < 0.000001
}

func (c *RaybetWSSClient) recordPublishOdds(recordCount int, hitCount int64, changedCount int64, sample []RaybetWSSOddsSample) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.publishOddsMessages++
	c.publishOddsRecords += int64(recordCount)
	c.watchlistHitRecords += hitCount
	c.changedRecords += changedCount
	c.lastPublishOddsAt = time.Now()
	c.lastPublishSample = append([]RaybetWSSOddsSample(nil), sample...)
}

func flattenPayload(payload any) []map[string]any {
	switch t := payload.(type) {
	case []any:
		var out []map[string]any
		for _, item := range t {
			out = append(out, flattenPayload(item)...)
		}
		return out
	case map[string]any:
		var out []map[string]any
		for _, key := range []string{"data", "result", "odds", "items", "list"} {
			if child, ok := t[key]; ok {
				out = append(out, flattenPayload(child)...)
			}
		}
		if len(out) > 0 {
			return out
		}
		return []map[string]any{t}
	default:
		return nil
	}
}

type StakePoller struct {
	cfg        Config
	collector  Collector
	onOdds     func(RawMarket)
	onEvent    func(OddsUpdateEvent)
	mu         sync.Mutex
	cancel     context.CancelFunc
	status     string
	watch      []WatchItem
	lastStake  map[string]RawMarket
	lastPollAt time.Time
}

type StakePollStats struct {
	Watchlist   int
	Fixtures    int
	Matches     int
	Changed     int
	Unavailable int
	Error       string
}

func NewStakePoller(cfg Config, collector Collector, onOdds func(RawMarket), onEvent func(OddsUpdateEvent)) *StakePoller {
	status := "ready"
	if cfg.StakeAPIKey == "" && cfg.FixtureStakeJSON == "" {
		status = "missing_api_key"
	}
	return &StakePoller{cfg: cfg, collector: collector, onOdds: onOdds, onEvent: onEvent, status: status}
}

func (p *StakePoller) Status() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status
}

func (p *StakePoller) LastPollAt() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastPollAt
}

func (p *StakePoller) SetWatchlist(watch []WatchItem) {
	p.Stop()
	p.setWatchlistState(watch)
}

func (p *StakePoller) UpdateWatchlist(watch []WatchItem) {
	p.UpdateWatchlistWithInterval(watch, p.cfg.StakePollSeconds)
}

func (p *StakePoller) UpdateWatchlistWithInterval(watch []WatchItem, intervalSeconds int) {
	p.Stop()
	if !p.setWatchlistState(watch) {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.mu.Lock()
	p.cancel = cancel
	p.mu.Unlock()
	go p.run(ctx, intervalSeconds)
}

func (p *StakePoller) setWatchlistState(watch []WatchItem) bool {
	if p.cfg.StakeAPIKey == "" && p.cfg.FixtureStakeJSON == "" {
		p.mu.Lock()
		p.watch = watch
		p.status = "missing_api_key"
		p.mu.Unlock()
		return false
	}
	if !hasStakeWatch(watch) {
		p.mu.Lock()
		p.watch = watch
		p.status = "idle"
		p.mu.Unlock()
		return false
	}
	p.mu.Lock()
	p.watch = watch
	p.lastStake = stakeWatchState(watch)
	p.status = "polling"
	p.mu.Unlock()
	return true
}

func (p *StakePoller) Stop() {
	p.mu.Lock()
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.mu.Unlock()
}

func (p *StakePoller) run(ctx context.Context, intervalSeconds int) {
	interval := time.Duration(max(1, intervalSeconds)) * time.Second
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		p.pollOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (p *StakePoller) PollOnce(ctx context.Context) StakePollStats {
	return p.pollOnce(ctx)
}

func (p *StakePoller) pollOnce(ctx context.Context) StakePollStats {
	p.mu.Lock()
	watch := append([]WatchItem(nil), p.watch...)
	lastStake := make(map[string]RawMarket, len(p.lastStake))
	for key, item := range p.lastStake {
		lastStake[key] = item
	}
	p.mu.Unlock()
	stats := StakePollStats{Watchlist: len(watch)}
	fixtureSet := map[string]bool{}
	for _, item := range watch {
		if item.Stake != nil {
			fixtureSet[stakeFixtureLookupKey(*item.Stake)] = true
		}
	}
	var fixtureIDs []string
	for id := range fixtureSet {
		fixtureIDs = append(fixtureIDs, id)
	}
	stats.Fixtures = len(fixtureIDs)
	if len(fixtureIDs) == 0 {
		return stats
	}
	matches, err := p.collector.RefreshStakeFixtures(ctx, fixtureIDs, nilSafeAssets())
	if err != nil {
		stats.Error = err.Error()
		if len(matches) == 0 {
			p.mu.Lock()
			if hasStakeWatch(p.watch) {
				p.status = "error: " + err.Error()
			} else {
				p.status = "idle"
			}
			p.lastPollAt = time.Now()
			p.mu.Unlock()
			return stats
		}
	}
	stats.Matches = len(matches)
	wanted := map[string]RawMarket{}
	for _, item := range watch {
		if item.Stake != nil {
			wanted[item.Stake.ProviderMatchID+"::"+item.Stake.RuntimeRef] = *item.Stake
		}
	}
	for _, match := range matches {
		if !isRawMatchPrematch(match, time.Now(), scanStartBuffer) {
			continue
		}
		for _, market := range match.Markets {
			if base, ok := wanted[market.ProviderMatchID+"::"+market.RuntimeRef]; ok {
				key := market.ProviderMatchID + "::" + market.RuntimeRef
				previous := base
				if item, ok := lastStake[key]; ok {
					previous = item
				}
				changed := marketChanged(previous, market)
				unavailable := !market.Available || !isValidDecimalOdds(market.Odds) || (market.Status != "" && !isAvailableStatus(market.Status))
				if changed {
					stats.Changed++
				}
				if unavailable {
					stats.Unavailable++
				}
				if (changed || unavailable) && p.onEvent != nil {
					p.onEvent(OddsUpdateEvent{
						Provider:        "stake",
						Source:          "http_poll",
						ProviderMatchID: market.ProviderMatchID,
						RuntimeRef:      market.RuntimeRef,
						Odds:            market.Odds,
						PreviousOdds:    previous.Odds,
						Status:          market.Status,
						LastUpdate:      market.LastUpdate,
						WatchlistHit:    true,
						Changed:         changed,
						ReceivedAt:      time.Now(),
					})
				}
				stateMarket := market
				stateMarket.UpdatedAt = time.Now()
				p.mu.Lock()
				if p.lastStake == nil {
					p.lastStake = map[string]RawMarket{}
				}
				p.lastStake[key] = stateMarket
				p.mu.Unlock()
				lastStake[key] = stateMarket
				if unavailable {
					continue
				}
				base.Odds = market.Odds
				base.Available = market.Available
				base.Status = market.Status
				base.LastUpdate = market.LastUpdate
				base.UpdatedAt = time.Now()
				if changed && p.onOdds != nil {
					p.onOdds(base)
				}
			}
		}
	}
	p.mu.Lock()
	if hasStakeWatch(p.watch) {
		if stats.Error != "" {
			p.status = "warning: " + stats.Error
		} else {
			p.status = "polling"
		}
	} else {
		p.status = "idle"
	}
	p.lastPollAt = time.Now()
	p.mu.Unlock()
	return stats
}

func hasStakeWatch(watch []WatchItem) bool {
	for _, item := range watch {
		if item.Stake != nil {
			return true
		}
	}
	return false
}

func stakeWatchState(watch []WatchItem) map[string]RawMarket {
	state := map[string]RawMarket{}
	for _, item := range watch {
		if item.Stake == nil {
			continue
		}
		state[item.Stake.ProviderMatchID+"::"+item.Stake.RuntimeRef] = *item.Stake
	}
	return state
}

func marketChanged(previous, current RawMarket) bool {
	return previous.Odds != current.Odds || previous.Status != current.Status || previous.Available != current.Available
}

func stakeFixtureLookupKey(market RawMarket) string {
	if market.ProviderMatchSlug != "" {
		return market.ProviderMatchSlug
	}
	return market.ProviderMatchID
}

func nilSafeAssets() *AssetIndex {
	return &AssetIndex{TeamMappings: map[string]ProviderTeamMapping{}}
}

func writeSSE(w http.ResponseWriter, r *http.Request, hub *EventHub) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	ch := hub.Subscribe()
	defer hub.Unsubscribe(ch)
	flusher, _ := w.(http.Flusher)
	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			var buf bytes.Buffer
			buf.WriteString("data: ")
			buf.Write(msg)
			buf.WriteString("\n\n")
			_, _ = w.Write(buf.Bytes())
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
