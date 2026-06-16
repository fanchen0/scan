package scan

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRaybetSocketClusterMessages(t *testing.T) {
	var handshake map[string]any
	if err := json.Unmarshal(raybetHandshakeMessage(), &handshake); err != nil {
		t.Fatalf("handshake json: %v", err)
	}
	if handshake["event"] != "#handshake" || int(handshake["cid"].(float64)) != 1 {
		t.Fatalf("bad handshake: %+v", handshake)
	}
	if raybetMessageRID([]byte(`{"rid":1,"data":{"pingTimeout":20000}}`)) != 1 {
		t.Fatal("expected rid=1")
	}
	var subscribe map[string]any
	if err := json.Unmarshal(raybetSubscribeMatchMessage(), &subscribe); err != nil {
		t.Fatalf("subscribe json: %v", err)
	}
	data := subscribe["data"].(map[string]any)
	if subscribe["event"] != "#subscribe" || data["channel"] != "match" || int(subscribe["cid"].(float64)) != 2 {
		t.Fatalf("bad subscribe: %+v", subscribe)
	}
}

func TestRaybetPublishOnlyUpdatesWatchlistMatchOdds(t *testing.T) {
	var events []OddsUpdateEvent
	client := NewRaybetWSSClient(Config{RaybetWSSURL: "wss://example.test/socketcluster/"}, nil, func(event OddsUpdateEvent) {
		events = append(events, event)
	})
	client.watch = []WatchItem{{
		Raybet: &RawMarket{
			Provider:        "raybet",
			ProviderMatchID: "38396632",
			RuntimeRef:      "74160289",
			Odds:            1.9,
			Available:       true,
		},
	}}
	body := []byte(`{"event":"#publish","data":{"channel":"match","data":{"source":"odds","odds":[{"id":74160289,"match_id":38396632,"odds":"2.41","last_update":"1781137043","status":1},{"id":999,"match_id":38396632,"odds":"9.99","status":1}]}}}`)
	updates := client.parseRaybetMessage(body)
	if len(updates) != 1 {
		t.Fatalf("updates=%d want 1", len(updates))
	}
	if updates[0].RuntimeRef != "74160289" || updates[0].Odds != 2.41 || !updates[0].Available || updates[0].LastUpdate != "1781137043" {
		t.Fatalf("bad update: %+v", updates[0])
	}
	stats := client.Stats()
	if stats.PublishOddsMessages != 1 || stats.PublishOddsRecords != 2 || stats.WatchlistHitRecords != 1 || stats.ChangedRecords != 1 {
		t.Fatalf("bad wss stats: %+v", stats)
	}
	if len(stats.LastPublishSample) != 2 {
		t.Fatalf("sample count=%d want 2", len(stats.LastPublishSample))
	}
	if stats.LastPublishSample[0].MatchID != "38396632" || stats.LastPublishSample[0].OddsID != "74160289" || !stats.LastPublishSample[0].WatchlistHit || !stats.LastPublishSample[0].Changed {
		t.Fatalf("bad hit sample: %+v", stats.LastPublishSample[0])
	}
	if stats.LastPublishSample[1].WatchlistHit || stats.LastPublishSample[1].Changed {
		t.Fatalf("bad miss sample: %+v", stats.LastPublishSample[1])
	}
	if len(events) != 1 {
		t.Fatalf("events=%d want 1", len(events))
	}
	if !events[0].WatchlistHit || !events[0].Changed || events[0].ProviderMatchID != "38396632" || events[0].RuntimeRef != "74160289" {
		t.Fatalf("bad hit event: %+v", events[0])
	}
	updates = client.parseRaybetMessage(body)
	if len(updates) != 0 {
		t.Fatalf("repeat updates=%d want 0", len(updates))
	}
	stats = client.Stats()
	if stats.ChangedRecords != 1 {
		t.Fatalf("repeat message should not increment changed records: %+v", stats)
	}
	if updates := client.parseRaybetMessage([]byte(`{"event":"#publish","data":{"channel":"other","data":{"source":"odds","odds":[]}}}`)); len(updates) != 0 {
		t.Fatalf("non-match channel updated: %+v", updates)
	}
}

func TestRaybetPublishDoesNotOverwriteOddsWithLineValue(t *testing.T) {
	var events []OddsUpdateEvent
	client := NewRaybetWSSClient(Config{RaybetWSSURL: "wss://example.test/socketcluster/"}, nil, func(event OddsUpdateEvent) {
		events = append(events, event)
	})
	client.watch = []WatchItem{{
		Raybet: &RawMarket{
			Provider:        "raybet",
			ProviderMatchID: "38390001",
			RuntimeRef:      "74100001",
			DisplayMarket:   "final / 地图总数 / 大于 3.5",
			LineKey:         "3.5",
			Odds:            1.38,
			Available:       true,
			Status:          "1",
		},
	}}

	body := []byte(`{"event":"#publish","data":{"channel":"match","data":{"source":"odds","odds":[{"id":74100001,"match_id":38390001,"odds":"3.5","last_update":"1781137043","status":1}]}}}`)
	updates := client.parseRaybetMessage(body)
	if len(updates) != 0 {
		t.Fatalf("line-only wss payload should not update odds: %+v", updates)
	}
	if len(events) != 0 {
		t.Fatalf("line-only wss payload should stay silent, events=%d", len(events))
	}
	stats := client.Stats()
	if stats.WatchlistHitRecords != 1 || stats.ChangedRecords != 0 {
		t.Fatalf("bad stats for line-only payload: %+v", stats)
	}
	if len(stats.LastPublishSample) != 1 {
		t.Fatalf("sample count=%d want 1", len(stats.LastPublishSample))
	}
	if stats.LastPublishSample[0].Changed {
		t.Fatalf("line-only sample should not be changed: %+v", stats.LastPublishSample[0])
	}
}

func TestRaybetPublishPrefersExplicitPriceOverLineValue(t *testing.T) {
	client := NewRaybetWSSClient(Config{RaybetWSSURL: "wss://example.test/socketcluster/"}, nil, nil)
	client.watch = []WatchItem{{
		Raybet: &RawMarket{
			Provider:        "raybet",
			ProviderMatchID: "38390001",
			RuntimeRef:      "74100001",
			DisplayMarket:   "final / 地图总数 / 大于 3.5",
			LineKey:         "3.5",
			Odds:            1.38,
			Available:       true,
			Status:          "1",
		},
	}}

	body := []byte(`{"event":"#publish","data":{"channel":"match","data":{"source":"odds","odds":[{"id":74100001,"match_id":38390001,"odds":"3.5","price":"1.44","last_update":"1781137044","status":1}]}}}`)
	updates := client.parseRaybetMessage(body)
	if len(updates) != 1 {
		t.Fatalf("updates=%d want 1", len(updates))
	}
	if updates[0].Odds != 1.44 {
		t.Fatalf("odds=%v want explicit price 1.44", updates[0].Odds)
	}
	stats := client.Stats()
	if stats.ChangedRecords != 1 || len(stats.LastPublishSample) != 1 || stats.LastPublishSample[0].Odds != 1.44 {
		t.Fatalf("bad stats after explicit price: %+v", stats)
	}
}

func TestStakeFixtureSlugAndFlattenedMarkets(t *testing.T) {
	collector := &HTTPCollector{}
	payload := map[string]any{
		"fixture": map[string]any{
			"id":          "fixture-uuid",
			"slug":        "fixture-slug",
			"name":        "Alpha - Beta",
			"status":      "active",
			"competitors": []any{"Alpha", "Beta"},
		},
		"sport":      map[string]any{"name": "League of Legends", "slug": "league-of-legends"},
		"category":   map[string]any{"name": "International", "slug": "international-3"},
		"tournament": map[string]any{"id": "tournament-uuid", "name": "EMEA Masters", "slug": "emea-masters-t10"},
		"groups": []any{
			map[string]any{
				"name": "Match Winner - Twoway",
				"markets": []any{
					[]any{
						map[string]any{
							"id":         "market-1",
							"name":       "Match Winner - Twoway",
							"status":     "active",
							"specifiers": "way=two",
							"updatedAt":  "111",
							"outcomes": []any{
								map[string]any{"id": "outcome-a", "name": "Alpha", "odds": "1.80", "active": true},
								map[string]any{"id": "outcome-b", "name": "Beta", "odds": "2.05", "active": true},
							},
						},
					},
				},
			},
		},
	}
	match, ok := collector.parseStakeFixture(payload, nilSafeAssets())
	if !ok {
		t.Fatal("expected stake fixture")
	}
	if match.ProviderMatchID != "fixture-uuid" || match.ProviderMatchSlug != "fixture-slug" {
		t.Fatalf("bad fixture ids: %+v", match)
	}
	if match.ProviderURL != "https://stake.com/zh/sports/league-of-legends/international-3/emea-masters-t10/fixture-slug" {
		t.Fatalf("bad provider url: %s", match.ProviderURL)
	}
	if len(match.Markets) != 2 {
		t.Fatalf("markets=%d want 2", len(match.Markets))
	}
	if match.Markets[0].ProviderMatchID != "fixture-uuid" || match.Markets[0].ProviderMatchSlug != "fixture-slug" {
		t.Fatalf("bad market fixture ids: %+v", match.Markets[0])
	}
	if match.Markets[0].ProviderURL != match.ProviderURL || match.Markets[0].ProviderCategorySlug != "international-3" {
		t.Fatalf("bad market provider path: %+v", match.Markets[0])
	}
	if !match.Markets[0].Available || match.Markets[0].RuntimeRef != "market-1::outcome-a::way=two" || match.Markets[0].LastUpdate != "111" {
		t.Fatalf("bad market: %+v", match.Markets[0])
	}
}

func TestStakeProviderURL(t *testing.T) {
	got := stakeProviderURL("counter-strike", "international-3", "european-pro-league-series-7-t10", "698050-tdk-young-ninjas")
	want := "https://stake.com/zh/sports/counter-strike/international-3/european-pro-league-series-7-t10/698050-tdk-young-ninjas"
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestStakeTopLevelArrayResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`[{"slug":"league-of-legends-sr","type":"esport"}]`))
	}))
	defer server.Close()

	collector := NewCollector(Config{
		StakeOddsDataBase: server.URL,
		StakeAPIKey:       "test-key",
	})
	payload, err := collector.(*HTTPCollector).stakeGet(context.Background(), "/sports")
	if err != nil {
		t.Fatal(err)
	}
	sports := stakeList(payload, "sports")
	if len(sports) != 1 || sports[0]["slug"] != "league-of-legends-sr" {
		t.Fatalf("unexpected sports: %+v", sports)
	}
}

func TestStakePollReportsFixtureRefreshErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad key", http.StatusUnauthorized)
	}))
	defer server.Close()

	collector := NewCollector(Config{
		StakeOddsDataBase: server.URL,
		StakeAPIKey:       "test-key",
	})
	market := RawMarket{
		Provider:        "stake",
		ProviderMatchID: "fixture-1",
		RuntimeRef:      "market-1::outcome-a",
		Odds:            1.8,
		Available:       true,
		Status:          "true",
	}
	poller := &StakePoller{
		cfg:       Config{StakeAPIKey: "test-key"},
		collector: collector,
		watch:     []WatchItem{{Stake: &market}},
		lastStake: map[string]RawMarket{"fixture-1::market-1::outcome-a": market},
	}
	stats := poller.pollOnce(context.Background())
	if stats.Error == "" {
		t.Fatal("expected stake poll error")
	}
	if status := poller.Status(); !strings.HasPrefix(status, "error: ") {
		t.Fatalf("status=%q want error", status)
	}
}

func TestStakePollSkipsUnchangedWatchMarkets(t *testing.T) {
	market := RawMarket{
		Provider:        "stake",
		ProviderMatchID: "fixture-1",
		RuntimeRef:      "market-1::outcome-a",
		Odds:            1.8,
		Available:       true,
		Status:          "true",
	}
	collector := &fakeRefreshCollector{matches: []RawMatch{{
		Provider:        "stake",
		ProviderMatchID: "fixture-1",
		GameType:        "LOL",
		StartTime:       time.Now().Add(time.Hour),
		Status:          "prematch",
		RawStatus:       "active",
		Markets:         []RawMarket{market},
	}}}
	var events []OddsUpdateEvent
	var oddsUpdates []RawMarket
	poller := &StakePoller{
		cfg:       Config{StakeAPIKey: "test-key"},
		collector: collector,
		onEvent: func(event OddsUpdateEvent) {
			events = append(events, event)
		},
		onOdds: func(update RawMarket) {
			oddsUpdates = append(oddsUpdates, update)
		},
		watch:     []WatchItem{{Stake: &market}},
		lastStake: map[string]RawMarket{"fixture-1::market-1::outcome-a": market},
	}
	poller.pollOnce(context.Background())
	if len(events) != 0 || len(oddsUpdates) != 0 {
		t.Fatalf("unchanged poll should be silent, events=%d odds=%d", len(events), len(oddsUpdates))
	}

	collector.matches[0].Markets[0].Odds = 1.95
	poller.pollOnce(context.Background())
	if len(events) != 1 || len(oddsUpdates) != 1 {
		t.Fatalf("changed poll should emit once, events=%d odds=%d", len(events), len(oddsUpdates))
	}
	poller.pollOnce(context.Background())
	if len(events) != 1 || len(oddsUpdates) != 1 {
		t.Fatalf("repeated unchanged poll should stay silent, events=%d odds=%d", len(events), len(oddsUpdates))
	}
}

type fakeRefreshCollector struct {
	matches []RawMatch
}

func (f *fakeRefreshCollector) Collect(ctx context.Context, assets *AssetIndex) ([]RawMatch, error) {
	return f.matches, nil
}

func (f *fakeRefreshCollector) RefreshStakeFixtures(ctx context.Context, fixtureIDs []string, assets *AssetIndex) ([]RawMatch, error) {
	return f.matches, nil
}
