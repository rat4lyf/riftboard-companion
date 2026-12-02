package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestEnrichRoleQuestItemsFromTargetedRiotAPI(t *testing.T) {
	seen := map[string]bool{}
	var seenMu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/liveclientdata/playeritems" {
			t.Errorf("unexpected endpoint %s", r.URL.Path)
		}
		id := r.URL.Query().Get("riotId")
		seenMu.Lock()
		seen[id] = true
		seenMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if id == "ADC#NA1" {
			_ = json.NewEncoder(w).Encode([]any{map[string]any{"itemID": float64(1207), "slot": float64(8), "count": float64(1)}})
		} else {
			_ = json.NewEncoder(w).Encode([]any{map[string]any{"itemID": float64(2055), "slot": float64(7), "count": float64(2)}})
		}
	}))
	defer srv.Close()
	adc := map[string]any{"position": "BOTTOM", "riotId": "ADC#NA1", "items": []any{map[string]any{"itemID": float64(3006), "slot": float64(2), "count": float64(1)}}}
	sup := map[string]any{"position": "UTILITY", "riotId": "SUP#NA1", "items": []any{map[string]any{"itemID": float64(3867), "slot": float64(0), "count": float64(1)}}}
	raw := map[string]any{"allPlayers": []any{adc, sup, map[string]any{"position": "TOP", "riotId": "TOP#NA1"}}}
	enrichRoleQuestItemsAt(context.Background(), srv.Client(), raw, srv.URL+"/liveclientdata/playeritems")
	if len(list(adc["items"])) != 2 {
		t.Fatalf("expected original boots + new quest marker: %+v", adc["items"])
	}
	if len(list(sup["items"])) != 2 {
		t.Fatalf("expected original support item + new wards: %+v", sup["items"])
	}
	if !seen["ADC#NA1"] || !seen["SUP#NA1"] {
		t.Errorf("missed IDs: %+v", seen)
	}
	if seen["TOP#NA1"] {
		t.Error("unnecessary TOP lookup")
	}
}
func TestMergeRiotInventorySlotDoesNotDuplicate(t *testing.T) {
	orig := []any{map[string]any{"itemID": float64(3340), "slot": float64(6)}}
	incoming := []any{map[string]any{"itemID": float64(3364), "slot": float64(6)}, map[string]any{"itemID": float64(1207), "slot": float64(7)}}
	merged := mergeRiotInventorySlots(orig, incoming)
	if len(merged) != 2 {
		t.Fatalf("expected 2 unique slots, got %d", len(merged))
	}
	if nn(object(merged[0])["itemID"]) != 3364 {
		t.Fatal("did not use fresh trinket")
	}
}
