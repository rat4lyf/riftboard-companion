package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func automaticQuestItem(id, slot, count int) map[string]any {
	return map[string]any{"itemID": float64(id), "slot": float64(slot), "count": float64(count)}
}
func automaticSupportGame(blue, red []any) map[string]any {
	return map[string]any{"allPlayers": []any{
		map[string]any{"position": "UTILITY", "team": "ORDER", "summonerName": "support-blue", "items": blue},
		map[string]any{"position": "UTILITY", "team": "CHAOS", "summonerName": "support-red", "items": red},
	}}
}
func automaticADCGame(seconds float64, blue, red []any) map[string]any {
	game := questTestGame(seconds, blue)
	object(list(game["allPlayers"])[1])["items"] = red
	return game
}
func automaticPlayerItems(game map[string]any, player int) []any {
	return list(object(list(game["allPlayers"])[player])["items"])
}
func automaticCountID(items []any, id int) int {
	n := 0
	for _, raw := range items {
		if nn(object(raw)["itemID"]) == id {
			n++
		}
	}
	return n
}

func TestQuestInventorySourcesRunIndependentlyForBothSupportTeams(t *testing.T) {
	var listCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/items" {
			<-r.Context().Done()
			return
		}
		listCalls.Add(1)
		json.NewEncoder(w).Encode(list(automaticSupportGame([]any{automaticQuestItem(2055, 7, 2)}, []any{automaticQuestItem(2055, 8, 1)})["allPlayers"]))
	}))
	defer server.Close()
	game := automaticSupportGame(nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	started := time.Now()
	enrichRoleQuestItemsFromEndpoints(ctx, server.Client(), game, server.URL+"/items", server.URL+"/list")
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("enrichment exceeded deadline: %v", elapsed)
	}
	if listCalls.Load() != 1 {
		t.Fatal("slow targeted requests starved playerlist")
	}
	for i, expected := range []int{2, 1} {
		items := automaticPlayerItems(game, i)
		if len(items) != 1 || nn(object(items[0])["count"]) != expected {
			t.Fatalf("team %d missed independent ward observation: %+v", i, items)
		}
	}
}

func TestExplicitRiotInventoryClearsDifferFromSparseOmission(t *testing.T) {
	for _, tc := range []struct {
		name     string
		incoming []any
		expected int
	}{
		{"sparse empty array", []any{}, 1},
		{"unrelated sparse item", []any{automaticQuestItem(3364, 6, 1)}, 1},
		{"explicit empty slot", []any{automaticQuestItem(0, 7, 0)}, 0},
		{"explicit zero ward count", []any{automaticQuestItem(2055, 7, 0)}, 0},
		{"empty unrelated extra slot", []any{automaticQuestItem(0, 8, 0)}, 1},
		{"missing item ID", []any{map[string]any{"slot": float64(7)}}, 1},
		{"missing slot", []any{map[string]any{"itemID": float64(0)}}, 1},
		{"negative slot", []any{automaticQuestItem(0, -1, 0)}, 1},
		{"fractional slot", []any{map[string]any{"itemID": float64(0), "slot": 7.5}}, 1},
		{"out of range slot", []any{automaticQuestItem(0, 33, 0)}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := []any{automaticQuestItem(2055, 7, 2), automaticQuestItem(3867, 0, 1)}
			merged := mergeRiotInventorySlots(original, tc.incoming)
			if got := automaticCountID(merged, 2055); got != tc.expected {
				t.Fatalf("ward presence got %d, expected %d: %+v", got, tc.expected, merged)
			}
			if automaticCountID(merged, 3867) != 1 {
				t.Fatal("clear changed unrelated support equipment")
			}
		})
	}
}
func TestZeroWardCountDoesNotClearUnrelatedItemInSameSlot(t *testing.T) {
	original := []any{automaticQuestItem(3867, 0, 1)}
	merged := mergeRiotInventorySlots(original, []any{automaticQuestItem(2055, 0, 0)})
	if !reflect.DeepEqual(original, merged) {
		t.Fatalf("zero ward count erased different equipment: %+v", merged)
	}
}

func TestFreshTargetedBootUpgradeOverridesAggregateForBothTeams(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("riotId") == "adc1" {
			json.NewEncoder(w).Encode([]any{automaticQuestItem(3006, 2, 1), automaticQuestItem(0, 7, 0)})
		} else {
			json.NewEncoder(w).Encode([]any{automaticQuestItem(3111, 8, 1)})
		}
	}))
	defer server.Close()
	start := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
	tracker := &QuestPurchaseTracker{}
	old := automaticADCGame(700, []any{automaticQuestItem(1001, 7, 1)}, []any{automaticQuestItem(1001, 7, 1)})
	tracker.Observe(old, start.Add(700*time.Second))
	current := automaticADCGame(702, []any{automaticQuestItem(1001, 7, 1), automaticQuestItem(3031, 0, 1)}, []any{automaticQuestItem(1001, 7, 1)})
	enrichRoleQuestItemsAt(context.Background(), server.Client(), current, server.URL)
	tracker.Observe(current, start.Add(702*time.Second))
	tracker.Decorate(current)
	for i, expected := range []int{3006, 3111} {
		items := automaticPlayerItems(current, i)
		if automaticCountID(items, 1001) != 0 || automaticCountID(items, expected) != 1 {
			t.Fatalf("team %d did not replace old boot with %d: %+v", i, expected, items)
		}
	}
	if automaticCountID(automaticPlayerItems(current, 0), 1207) != 1 {
		t.Fatal("new normal-slot boot lost previously proved quest completion")
	}
	if automaticCountID(automaticPlayerItems(current, 0), 3031) != 1 {
		t.Fatal("upgrade removed unrelated item")
	}
	missing := automaticADCGame(704, []any{}, []any{})
	tracker.Observe(missing, start.Add(704*time.Second))
	tracker.Decorate(missing)
	if automaticCountID(automaticPlayerItems(missing, 0), 3006) != 1 || automaticCountID(automaticPlayerItems(missing, 1), 3111) != 1 {
		t.Fatal("later sparse omission lost the latest observed boots")
	}
}

func TestAmbiguousTargetedBootsDoNotChooseAnUpgrade(t *testing.T) {
	p := map[string]any{"position": "BOTTOM", "items": []any{automaticQuestItem(1001, 7, 1)}}
	applyQuestInventoryObservation(p, questInventoryObservation{Available: true, Items: []any{automaticQuestItem(3006, 1, 1), automaticQuestItem(3111, 2, 1)}}, true)
	items := list(p["items"])
	if len(items) != 1 || nn(object(items[0])["itemID"]) != 1001 {
		t.Fatalf("ambiguous observations guessed a boot: %+v", items)
	}
}

func TestKnownRoleBootClearDoesNotResurrectHistoryAndAllowsLaterPurchase(t *testing.T) {
	start := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
	tracker := &QuestPurchaseTracker{}
	tracker.Observe(automaticADCGame(700, []any{automaticQuestItem(3006, 7, 1)}, []any{}), start.Add(700*time.Second))
	current := automaticADCGame(702, []any{}, []any{})
	applyQuestInventoryObservation(object(list(current["allPlayers"])[0]), questInventoryObservation{Available: true, Items: []any{automaticQuestItem(0, 7, 0)}}, true)
	tracker.Observe(current, start.Add(702*time.Second))
	tracker.Decorate(current)
	if len(automaticPlayerItems(current, 0)) != 0 {
		t.Fatal("explicitly cleared quest boot was reconstructed from cache")
	}
	if !tracker.history.Records["BLUE:BOTTOM"].Completed {
		t.Fatal("selling boot erased quest completion")
	}
	later := automaticADCGame(704, []any{automaticQuestItem(3111, 2, 1)}, []any{})
	tracker.Observe(later, start.Add(704*time.Second))
	tracker.Decorate(later)
	if automaticCountID(automaticPlayerItems(later, 0), 3111) != 1 || automaticCountID(automaticPlayerItems(later, 0), 1207) != 1 {
		t.Fatal("later actual purchase did not reuse completed quest slot")
	}
}
func TestUnrelatedEmptyExtraSlotDoesNotInvalidateObservedBootHistory(t *testing.T) {
	start := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
	tracker := &QuestPurchaseTracker{}
	tracker.Observe(automaticADCGame(700, []any{automaticQuestItem(3006, 7, 1)}, []any{}), start.Add(700*time.Second))
	current := automaticADCGame(702, []any{}, []any{})
	applyQuestInventoryObservation(object(list(current["allPlayers"])[0]), questInventoryObservation{Available: true, Items: []any{automaticQuestItem(0, 8, 0)}}, true)
	tracker.Observe(current, start.Add(702*time.Second))
	tracker.Decorate(current)
	if automaticCountID(automaticPlayerItems(current, 0), 3006) != 1 {
		t.Fatal("arbitrary empty extra slot deleted observed boots")
	}
}
func TestDirectlyClearedRoleBootDoesNotNeedPriorHistory(t *testing.T) {
	start := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
	current := automaticADCGame(700, []any{automaticQuestItem(3006, 7, 1)}, []any{})
	applyQuestInventoryObservation(object(list(current["allPlayers"])[0]), questInventoryObservation{Available: true, Items: []any{automaticQuestItem(0, 7, 0)}}, true)
	tracker := &QuestPurchaseTracker{}
	tracker.Observe(current, start.Add(700*time.Second))
	tracker.Decorate(current)
	if len(automaticPlayerItems(current, 0)) != 0 {
		t.Fatal("current explicit clear was replaced by inferred boots")
	}
	if !tracker.history.Records["BLUE:BOTTOM"].Completed {
		t.Fatal("reconciliation lost directly observed quest completion")
	}
}

func TestNormalSlotClearStillPermitsExistingQuestTransferFallback(t *testing.T) {
	start := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
	tracker := &QuestPurchaseTracker{}
	tracker.Observe(automaticADCGame(350, []any{automaticQuestItem(3006, 2, 1)}, []any{}), start.Add(350*time.Second))
	current := automaticADCGame(400, []any{automaticQuestItem(3006, 2, 1)}, []any{})
	applyQuestInventoryObservation(object(list(current["allPlayers"])[0]), questInventoryObservation{Available: true, Items: []any{automaticQuestItem(0, 2, 0)}}, true)
	tracker.Observe(current, start.Add(400*time.Second))
	for _, seconds := range []float64{402, 404} {
		current = automaticADCGame(seconds, []any{}, []any{})
		tracker.Observe(current, start.Add(time.Duration(seconds)*time.Second))
	}
	tracker.Decorate(current)
	if automaticCountID(automaticPlayerItems(current, 0), 3006) != 1 {
		t.Fatal("normal-slot transfer fallback was disabled")
	}
}

func TestSupportPlayerlistAppliesDecreasingAndExplicitZeroCountsWithoutCrossTeamLeak(t *testing.T) {
	var blueCount atomic.Int32
	blueCount.Store(1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(list(automaticSupportGame([]any{automaticQuestItem(2055, 7, int(blueCount.Load()))}, []any{automaticQuestItem(2055, 8, 2)})["allPlayers"]))
	}))
	defer server.Close()
	game := automaticSupportGame([]any{automaticQuestItem(2055, 7, 2)}, []any{automaticQuestItem(2055, 8, 2)})
	enrichSupportFromPlayerList(context.Background(), server.Client(), game, server.URL)
	if got := nn(object(automaticPlayerItems(game, 0)[0])["count"]); got != 1 {
		t.Fatalf("ward use was not reflected: %d", got)
	}
	blueCount.Store(0)
	enrichSupportFromPlayerList(context.Background(), server.Client(), game, server.URL)
	if len(automaticPlayerItems(game, 0)) != 0 {
		t.Fatal("explicit zero count left a stale control ward")
	}
	if got := nn(object(automaticPlayerItems(game, 1)[0])["count"]); got != 2 {
		t.Fatal("blue ward use changed red count")
	}
}

func TestCancelledQuestEnrichmentDoesNotMutatePlayerMaps(t *testing.T) {
	itemsStarted := make(chan struct{})
	listSent := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/items" {
			once.Do(func() { close(itemsStarted) })
			<-r.Context().Done()
			return
		}
		json.NewEncoder(w).Encode(list(automaticSupportGame([]any{automaticQuestItem(2055, 7, 2)}, []any{automaticQuestItem(2055, 8, 1)})["allPlayers"]))
		close(listSent)
	}))
	defer server.Close()
	game := automaticSupportGame([]any{}, []any{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		enrichRoleQuestItemsFromEndpoints(ctx, server.Client(), game, server.URL+"/items", server.URL+"/list")
		close(done)
	}()
	select {
	case <-itemsStarted:
	case <-time.After(time.Second):
		t.Fatal("targeted requests did not start")
	}
	select {
	case <-listSent:
	case <-time.After(time.Second):
		t.Fatal("independent roster did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancellation did not bound enrichment")
	}
	if len(automaticPlayerItems(game, 0)) != 0 || len(automaticPlayerItems(game, 1)) != 0 {
		t.Fatal("cancelled poll partially changed snapshots")
	}
}

func TestAggregateExplicitRoleBootClearSurvivesUnavailableEnrichment(t *testing.T) {
	for _, clear := range []map[string]any{automaticQuestItem(0, 7, 0), automaticQuestItem(3006, 7, 0)} {
		start := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
		tracker := &QuestPurchaseTracker{}
		tracker.Observe(automaticADCGame(700, []any{automaticQuestItem(3006, 7, 1)}, []any{}), start.Add(700*time.Second))
		current := automaticADCGame(702, []any{clear}, []any{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		}))
		enrichRoleQuestItemsAt(context.Background(), server.Client(), current, server.URL)
		server.Close()
		tracker.Observe(current, start.Add(702*time.Second))
		tracker.Decorate(current)
		if len(automaticPlayerItems(current, 0)) != 0 {
			t.Fatalf("aggregate clear resurrected cached boot: %+v", automaticPlayerItems(current, 0))
		}
	}
}

func TestNewPositiveTargetedBootWinsOverAggregateExplicitClear(t *testing.T) {
	start := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
	tracker := &QuestPurchaseTracker{}
	tracker.Observe(automaticADCGame(700, []any{automaticQuestItem(3006, 7, 1)}, []any{}), start.Add(700*time.Second))
	current := automaticADCGame(702, []any{automaticQuestItem(0, 7, 0)}, []any{})
	applyQuestInventoryObservation(object(list(current["allPlayers"])[0]), questInventoryObservation{Available: true, Items: []any{automaticQuestItem(3111, 7, 1)}}, true)
	tracker.Observe(current, start.Add(702*time.Second))
	tracker.Decorate(current)
	if automaticCountID(automaticPlayerItems(current, 0), 3111) != 1 {
		t.Fatal("older aggregate empty overruled current targeted boot")
	}
}

func TestRecordedRoleSlotClearSurvivesTrackerRestart(t *testing.T) {
	start := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
	tracker := &QuestPurchaseTracker{}
	tracker.Observe(automaticADCGame(700, []any{automaticQuestItem(3006, 8, 1)}, []any{}), start.Add(700*time.Second))
	encoded, err := json.Marshal(tracker.history)
	if err != nil {
		t.Fatal(err)
	}
	var saved QuestPurchaseHistory
	if err := json.Unmarshal(encoded, &saved); err != nil {
		t.Fatal(err)
	}
	restarted := &QuestPurchaseTracker{restored: &saved}
	current := automaticADCGame(702, []any{automaticQuestItem(0, 8, 0)}, []any{})
	restarted.Observe(current, start.Add(702*time.Second))
	restarted.Decorate(current)
	if len(automaticPlayerItems(current, 0)) != 0 {
		t.Fatal("restart lost the known role-slot clear association")
	}
}
