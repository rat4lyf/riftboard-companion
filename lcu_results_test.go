package main

import (
	"testing"
	"time"
)

func TestLCUResultUsesVerifiedLocalPlayer(t *testing.T) {
	stats := map[string]any{"gameId": float64(101), "gameLength": float64(880),
		"localPlayer": map[string]any{"stats": map[string]any{"WIN": float64(0)}}}
	id, result, duration := lcuOutcome(stats)
	if id != "101" || result != "L" || duration != 880 {
		t.Fatalf("unexpected %q %q %v", id, result, duration)
	}
}
func TestLCUResultTeamFallback(t *testing.T) {
	id, result, _ := lcuOutcome(map[string]any{"gameId": float64(102),
		"teams": []any{map[string]any{"isPlayerTeam": true, "isWinningTeam": true}}})
	if id != "102" || result != "W" {
		t.Fatalf("unexpected %q %q", id, result)
	}
}
func TestSurrenderLCUFallbackCountsOnceAndSkipsStaleScreen(t *testing.T) {
	now := time.Now().UTC()
	tracker := newSessionTracker(now)
	inGame := map[string]any{"gameData": map[string]any{"gameTime": float64(500)},
		"events": map[string]any{"Events": []any{map[string]any{"EventName": "GameStart"}}}}
	tracker.Observe(inGame, now.Add(time.Second))
	prev := map[string]any{"gameId": float64(100), "gameLength": float64(1900),
		"localPlayer": map[string]any{"stats": map[string]any{"WIN": float64(1)}}}
	current := map[string]any{"gameId": float64(101), "gameLength": float64(505),
		"localPlayer": map[string]any{"stats": map[string]any{"WIN": float64(0)}}}
	tracker.ObservePostGame(prev, true, now.Add(2*time.Second))
	if tracker.ObservePostGame(prev, false, now.Add(3*time.Second)) {
		t.Fatal("must ignore prior EOG")
	}
	if !tracker.ObservePostGame(current, false, now.Add(4*time.Second)) {
		t.Fatal("expected surrendered loss")
	}
	if tracker.ObservePostGame(current, false, now.Add(5*time.Second)) {
		t.Fatal("duplicate counted")
	}
	if len(tracker.Session.Results) != 1 || tracker.Session.Results[0].Outcome != "L" {
		t.Fatalf("unexpected %#v", tracker.Session.Results)
	}
}
func TestLCUFallbackRejectsMismatchedMatchDuration(t *testing.T) {
	now := time.Now().UTC()
	tracker := newSessionTracker(now)
	tracker.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(720)}, "events": map[string]any{"Events": []any{}}}, now)
	tracker.ObservePostGame(map[string]any{"gameId": float64(11)}, true, now)
	bad := map[string]any{"gameId": float64(12), "gameLength": float64(1700),
		"teams": []any{map[string]any{"isPlayerTeam": true, "isWinningTeam": false}}}
	if tracker.ObservePostGame(bad, false, now.Add(time.Second)) {
		t.Fatal("stale screen should not count")
	}
}

func TestLCUFallbackWorksWithoutPreviousMatch(t *testing.T) {
	now := time.Now().UTC()
	tracker := newSessionTracker(now)
	tracker.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(910)},
		"events": map[string]any{"Events": []any{map[string]any{"EventName": "GameStart"}}}}, now)
	tracker.ObservePostGame(map[string]any{"riftboardNoEOG": true}, true, now)
	end := map[string]any{"gameId": float64(501), "gameLength": float64(918),
		"teams": []any{map[string]any{"isPlayerTeam": true, "isWinningTeam": true}}}
	if !tracker.ObservePostGame(end, false, now.Add(2*time.Second)) {
		t.Fatal("expected game to count after empty EOG baseline")
	}
	if tracker.Session.Results[0].Outcome != "W" {
		t.Fatal("wanted W")
	}
}
