package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func assertBotCompletionSnapshot(t *testing.T, game map[string]any, completed bool) {
	t.Helper()
	snapshot, err := normalizeGame(game, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range snapshot.Players {
		if p.BotQuestCompleted != completed {
			t.Fatalf("%s completion = %v, want %v", p.Team, p.BotQuestCompleted, completed)
		}
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err = json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	for _, row := range list(wire["players"]) {
		p := object(row)
		if completed && p["botQuestCompleted"] != true {
			t.Fatal("wire payload lost completion")
		}
		if !completed {
			if _, exists := p["botQuestCompleted"]; exists {
				t.Fatal("unknown completion should be omitted for legacy compatibility")
			}
		}
	}
}

func TestBotQuestCompletionWithoutBootsSurvivesMissingMarkerAndNormalization(t *testing.T) {
	start := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
	tracker := &QuestPurchaseTracker{}
	marker := []any{automaticQuestItem(1207, 7, 1)}
	tracker.Observe(automaticADCGame(700, marker, marker), start.Add(700*time.Second))
	current := automaticADCGame(702, []any{}, []any{})
	tracker.Observe(current, start.Add(702*time.Second))
	tracker.Decorate(current)
	assertBotCompletionSnapshot(t, current, true)
	for i := 0; i < 2; i++ {
		if len(automaticPlayerItems(current, i)) != 0 {
			t.Fatal("completion manufactured an item for an empty/unreported slot")
		}
	}
}

func TestBotQuestWithoutBootsPersistsAndAcceptsFirstLatePurchase(t *testing.T) {
	start := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
	file := filepath.Join(t.TempDir(), "quest.json")
	tracker := &QuestPurchaseTracker{file: file}
	marker := []any{automaticQuestItem(1207, 7, 1)}
	tracker.Observe(automaticADCGame(700, marker, marker), start.Add(700*time.Second))
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var saved QuestPurchaseHistory
	if err = json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	resumed := &QuestPurchaseTracker{restored: &saved}
	empty := automaticADCGame(702, []any{}, []any{})
	resumed.Observe(empty, start.Add(702*time.Second))
	resumed.Decorate(empty)
	assertBotCompletionSnapshot(t, empty, true)
	later := automaticADCGame(704, []any{automaticQuestItem(3006, 2, 1)}, []any{automaticQuestItem(3111, 8, 1)})
	resumed.Observe(later, start.Add(704*time.Second))
	resumed.Decorate(later)
	assertBotCompletionSnapshot(t, later, true)
	for i, want := range []int{3006, 3111} {
		if automaticCountID(automaticPlayerItems(later, i), want) != 1 {
			t.Fatalf("side %d did not accept first late boot", i)
		}
	}
	if resumed.history.Records["BLUE:BOTTOM"].LatestBoot.ItemID != 3006 || resumed.history.Records["RED:BOTTOM"].LatestBoot.ItemID != 3111 {
		t.Fatal("first late purchase not retained")
	}
}

func TestBotQuestSlotRemainsUnlockedWhenReportedBootIsExplicitlyCleared(t *testing.T) {
	start := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
	tracker := &QuestPurchaseTracker{}
	boots := []any{automaticQuestItem(3006, 7, 1)}
	tracker.Observe(automaticADCGame(700, boots, boots), start.Add(700*time.Second))
	empty := []any{automaticQuestItem(0, 7, 0)}
	current := automaticADCGame(702, empty, empty)
	tracker.Observe(current, start.Add(702*time.Second))
	tracker.Decorate(current)
	assertBotCompletionSnapshot(t, current, true)
	for i := 0; i < 2; i++ {
		if len(automaticPlayerItems(current, i)) != 0 {
			t.Fatal("sold boots were restored")
		}
	}
}

func TestBotQuestCompletionDoesNotLeakIntoNextGame(t *testing.T) {
	start := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
	tracker := &QuestPurchaseTracker{}
	marker := []any{automaticQuestItem(1207, 7, 1)}
	old := automaticADCGame(700, marker, marker)
	tracker.Observe(old, start.Add(700*time.Second))
	tracker.Decorate(old)
	next := automaticADCGame(10, []any{}, []any{})
	object(next["gameData"])["gameId"] = float64(444555666)
	tracker.Observe(next, start.Add(800*time.Second))
	tracker.Decorate(next)
	assertBotCompletionSnapshot(t, next, false)
}

func TestBotQuestCompletionIsNotInventedFromElapsedTimeOrMissingBoots(t *testing.T) {
	start := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
	tracker := &QuestPurchaseTracker{}
	current := automaticADCGame(1900, []any{}, []any{})
	tracker.Observe(current, start.Add(1900*time.Second))
	tracker.Decorate(current)
	assertBotCompletionSnapshot(t, current, false)
}
