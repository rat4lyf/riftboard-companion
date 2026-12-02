package main

import (
	"encoding/json"
	"testing"
	"time"
)

func TestBotQuestBootsPreservedBeyondSevenItemsForBothTeams(t *testing.T) {
	slots := []any{}
	for i := 0; i < 7; i++ {
		id := 3000 + i
		if i == 6 {
			id = 3340
		}
		slots = append(slots, map[string]any{"itemID": float64(id), "slot": float64(i), "count": float64(1), "displayName": "Item"})
	}
	slots = append(slots, map[string]any{"itemID": float64(3006), "slot": float64(7), "count": float64(1), "displayName": "Berserker's Greaves"})
	raw := map[string]any{"allPlayers": []any{
		map[string]any{"championName": "Jinx", "team": "ORDER", "position": "BOTTOM", "items": slots},
		map[string]any{"championName": "Aphelios", "team": "CHAOS", "position": "BOTTOM", "items": slots},
	}}
	sn, err := normalizeGame(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, player := range sn.Players {
		if len(player.Items) != 8 {
			t.Fatalf("expected 8 items including quest boots for %s, got %d", player.Champion, len(player.Items))
		}
		if got := player.Items[7]; got.Slot != 7 || got.ID != 3006 {
			t.Fatalf("quest boots dropped/misplaced: %+v", got)
		}
	}
	data, _ := json.Marshal(sn)
	var decoded Snapshot
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Players[0].Items) != 8 {
		t.Fatal("quest boots omitted from uploaded snapshot")
	}
}

func TestBotQuestBootsSlotEightPreserved(t *testing.T) {
	raw := map[string]any{"allPlayers": []any{
		map[string]any{"team": "ORDER", "position": "BOTTOM", "items": []any{map[string]any{"itemID": float64(3006), "slot": float64(8)}}},
		map[string]any{"team": "CHAOS", "position": "BOTTOM"},
	}}
	sn, err := normalizeGame(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got := sn.Players[0].Items[0].Slot; got != 8 {
		t.Fatalf("lost extra item slot 8: %d", got)
	}
}
