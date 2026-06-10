package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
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
	cfg    Config
	store  *Store
	events *EventHub
	mu     sync.Mutex
	cancel context.CancelFunc
	status string
	watch  []WatchItem
}

func NewRaybetWSSClient(cfg Config, store *Store, events *EventHub) *RaybetWSSClient {
	status := "not_configured"
	if cfg.RaybetWSSURL != "" {
		status = "idle"
	}
	return &RaybetWSSClient{cfg: cfg, store: store, events: events, status: status}
}

func (c *RaybetWSSClient) Status() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

func (c *RaybetWSSClient) UpdateWatchlist(watch []WatchItem) {
	c.mu.Lock()
	c.watch = watch
	c.mu.Unlock()
	if c.cfg.RaybetWSSURL == "" {
		return
	}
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
	if c.cfg.RaybetWSSURL != "" {
		c.status = "stopped"
	}
	c.mu.Unlock()
}

func (c *RaybetWSSClient) run(ctx context.Context) {
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, c.cfg.RaybetWSSURL, nil)
	if err != nil {
		c.mu.Lock()
		c.status = "error: " + err.Error()
		c.mu.Unlock()
		return
	}
	defer conn.Close()
	c.mu.Lock()
	c.status = "connected"
	watch := append([]WatchItem(nil), c.watch...)
	c.mu.Unlock()
	for _, msg := range c.subscriptionMessages(watch) {
		if err := conn.WriteMessage(websocket.TextMessage, msg); err != nil {
			log.Printf("raybet subscribe: %v", err)
		}
	}
	if c.cfg.RaybetWSSPingSeconds > 0 {
		go func() {
			ticker := time.NewTicker(time.Duration(c.cfg.RaybetWSSPingSeconds) * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					_ = conn.WriteControl(websocket.PingMessage, []byte("ping"), time.Now().Add(3*time.Second))
				}
			}
		}()
	}
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		_, body, err := conn.ReadMessage()
		if err != nil {
			c.mu.Lock()
			c.status = "error: " + err.Error()
			c.mu.Unlock()
			return
		}
		for _, market := range c.parseRaybetMessage(body) {
			_ = c.store.SaveLiveMarket(market)
			c.events.Publish("odds", market)
		}
	}
}

func (c *RaybetWSSClient) subscriptionMessages(watch []WatchItem) [][]byte {
	byMatch := map[string][]string{}
	for _, item := range watch {
		if item.Raybet == nil {
			continue
		}
		byMatch[item.Raybet.ProviderMatchID] = append(byMatch[item.Raybet.ProviderMatchID], item.Raybet.RuntimeRef)
	}
	var messages [][]byte
	for matchID, refs := range byMatch {
		sort.Strings(refs)
		var quoted []string
		for _, ref := range refs {
			quoted = append(quoted, strconv.Quote(ref))
		}
		msg := strings.ReplaceAll(c.cfg.RaybetWSSSubscribeTpl, "{{match_id}}", matchID)
		msg = strings.ReplaceAll(msg, "{{odds_ids}}", strings.Join(quoted, ","))
		messages = append(messages, []byte(msg))
	}
	return messages
}

func (c *RaybetWSSClient) parseRaybetMessage(body []byte) []RawMarket {
	var payload any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil
	}
	records := flattenPayload(payload)
	c.mu.Lock()
	watch := append([]WatchItem(nil), c.watch...)
	c.mu.Unlock()
	byRef := map[string]RawMarket{}
	for _, item := range watch {
		if item.Raybet != nil {
			byRef[item.Raybet.ProviderMatchID+"::"+item.Raybet.RuntimeRef] = *item.Raybet
		}
	}
	var out []RawMarket
	for _, record := range records {
		matchID := firstNonEmpty(textAny(record["match_id"]), textAny(record["matchId"]))
		ref := firstNonEmpty(textAny(record["odds_id"]), textAny(record["oddsId"]), textAny(record["id"]))
		if base, ok := byRef[matchID+"::"+ref]; ok {
			if odds := asFloat(firstNonEmptyAny(record["odds"], record["price"])); odds > 0 {
				base.Odds = odds
			}
			if status := textAny(record["status"]); status != "" {
				base.Status = status
				base.Available = status == "1" || strings.EqualFold(status, "active")
			}
			base.Available = base.Available && base.Odds > 1
			base.UpdatedAt = time.Now()
			out = append(out, base)
		}
	}
	return out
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
	cfg       Config
	collector Collector
	store     *Store
	events    *EventHub
	mu        sync.Mutex
	cancel    context.CancelFunc
	status    string
	watch     []WatchItem
}

func NewStakePoller(cfg Config, collector Collector, store *Store, events *EventHub) *StakePoller {
	status := "ready"
	if cfg.StakeAPIKey == "" && cfg.FixtureStakeJSON == "" {
		status = "missing_api_key"
	}
	return &StakePoller{cfg: cfg, collector: collector, store: store, events: events, status: status}
}

func (p *StakePoller) Status() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status
}

func (p *StakePoller) UpdateWatchlist(watch []WatchItem) {
	p.Stop()
	p.mu.Lock()
	p.watch = watch
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.status = "polling"
	p.mu.Unlock()
	go p.run(ctx)
}

func (p *StakePoller) Stop() {
	p.mu.Lock()
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.mu.Unlock()
}

func (p *StakePoller) run(ctx context.Context) {
	interval := time.Duration(max(1, p.cfg.StakePollSeconds)) * time.Second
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

func (p *StakePoller) pollOnce(ctx context.Context) {
	p.mu.Lock()
	watch := append([]WatchItem(nil), p.watch...)
	p.mu.Unlock()
	fixtureSet := map[string]bool{}
	for _, item := range watch {
		if item.Stake != nil {
			fixtureSet[item.Stake.ProviderMatchID] = true
		}
	}
	var fixtureIDs []string
	for id := range fixtureSet {
		fixtureIDs = append(fixtureIDs, id)
	}
	if len(fixtureIDs) == 0 {
		return
	}
	matches, err := p.collector.RefreshStakeFixtures(ctx, fixtureIDs, nilSafeAssets())
	if err != nil {
		p.mu.Lock()
		p.status = "error: " + err.Error()
		p.mu.Unlock()
		return
	}
	wanted := map[string]RawMarket{}
	for _, item := range watch {
		if item.Stake != nil {
			wanted[item.Stake.ProviderMatchID+"::"+item.Stake.RuntimeRef] = *item.Stake
		}
	}
	for _, match := range matches {
		for _, market := range match.Markets {
			if base, ok := wanted[market.ProviderMatchID+"::"+market.RuntimeRef]; ok {
				base.Odds = market.Odds
				base.Available = market.Available
				base.Status = market.Status
				base.UpdatedAt = time.Now()
				_ = p.store.SaveLiveMarket(base)
				p.events.Publish("odds", base)
			}
		}
	}
	p.mu.Lock()
	p.status = "polling"
	p.mu.Unlock()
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
