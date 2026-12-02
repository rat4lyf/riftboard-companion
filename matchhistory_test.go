package main

import (
	"testing"
	"time"
)

func TestConfirmedHistoryAfterForceClose(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	tr := newSessionTracker(now.Add(-15 * time.Minute))
	start := now.Add(-12 * time.Minute)
	tr.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(650)}, "events": map[string]any{"Events": []any{}}}, start.Add(650*time.Second))
	if tr.currentMatchKey == "" {
		t.Fatal("no match observed")
	}
	id := tr.currentMatchKey
	creation := tr.matchStartEstimate.Add(-90 * time.Second)
	history := map[string]any{"games": map[string]any{"games": []any{
		map[string]any{"gameId": float64(80001), "gameCreation": float64(creation.UnixMilli()), "gameDuration": float64(1200),
			"participantIdentities": []any{map[string]any{"participantId": float64(2)}},
			"participants":          []any{map[string]any{"participantId": float64(2), "stats": map[string]any{"win": false}}}},
	}}}
	got := parseVerifiedHistory(history)
	if len(got) != 1 || got[0].Outcome != "L" {
		t.Fatalf("history decode: %+v", got)
	}
	if counted := tr.ObserveHistory(got, now.Add(20*time.Minute)); counted != 1 {
		t.Fatalf("expected recovered loss, got %d", counted)
	}
	if tr.Session.Results[0].MatchKey != id || tr.Session.Results[0].Outcome != "L" {
		t.Fatalf("wrong recovered game: %+v", tr.Session.Results)
	}
	if tr.ObserveHistory(got, now.Add(21*time.Minute)) != 0 {
		t.Fatal("duplicate result")
	}
}

func TestHistoryRejectsUnrelatedOrAmbiguousMatches(t *testing.T) {
	now := time.Now().UTC()
	tr := newSessionTracker(now.Add(-time.Minute))
	tr.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(20)}}, now)
	wrong := []VerifiedMatch{{ID: "different", CreatedAt: now.Add(-2 * time.Hour), Duration: 1200, Outcome: "W"}}
	if tr.ObserveHistory(wrong, now.Add(time.Minute)) != 0 {
		t.Fatal("unrelated result counted")
	}
	candidate := VerifiedMatch{ID: "a", CreatedAt: tr.matchStartEstimate, Duration: 1500, Outcome: "W"}
	if tr.ObserveHistory([]VerifiedMatch{candidate, {ID: "b", CreatedAt: tr.matchStartEstimate, Duration: 1500, Outcome: "L"}}, now.Add(time.Minute)) != 0 {
		t.Fatal("ambiguous result counted")
	}
}

func TestHistoryRequiresIdentityWhenMultipleParticipants(t *testing.T) {
	history := map[string]any{"games": map[string]any{"games": []any{map[string]any{
		"gameId": float64(123), "gameCreation": float64(time.Now().UnixMilli()),
		"participantIdentities": []any{}, "participants": []any{
			map[string]any{"participantId": float64(0), "stats": map[string]any{"win": true}},
			map[string]any{"participantId": float64(1), "stats": map[string]any{"win": false}},
		},
	}}}}
	if len(parseVerifiedHistory(history)) != 0 {
		t.Fatal("multi-player game without current identity should not count")
	}
}
