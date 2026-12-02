package main

import (
	"encoding/json"
	"testing"
	"time"
)

func testMatch(t *testing.T, elapsed float64, result string) map[string]any {
	t.Helper()
	var data map[string]any
	events := `[]`
	if result != "" {
		events = `[{"EventID":21,"EventName":"GameEnd","Result":"` + result + `"}]`
	}
	text := `{"gameData":{"gameTime":` + fmtNum(elapsed) + `},"events":{"Events":` + events + `}}`
	if err := json.Unmarshal([]byte(text), &data); err != nil {
		t.Fatal(err)
	}
	return data
}
func fmtNum(v float64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
func TestSessionStartAndGameEndDedup(t *testing.T) {
	now := time.Date(2026, 11, 3, 11, 0, 0, 0, time.UTC)
	tr := newSessionTracker(now)
	if tr.Session.StartedAt != now.UnixMilli() || len(tr.Session.ID) != 32 || len(tr.Session.Results) != 0 {
		t.Fatalf("bad session: %+v", tr.Session)
	}
	tr.Observe(testMatch(t, 100, ""), now)
	tr.Observe(testMatch(t, 200, "Win"), now.Add(100*time.Second))
	tr.Observe(testMatch(t, 201, "Win"), now.Add(101*time.Second))
	// Even with a frozen post-game timer the same GameEnd never counts twice.
	tr.Observe(testMatch(t, 201, "Win"), now.Add(240*time.Second))
	if len(tr.Session.Results) != 1 || tr.Session.Results[0].Outcome != "W" {
		t.Fatalf("duplicate win: %+v", tr.Session.Results)
	}
	tr.Observe(testMatch(t, 10, ""), now.Add(270*time.Second)) // new match: clock reset
	tr.Observe(testMatch(t, 400, "Lose"), now.Add(660*time.Second))
	if len(tr.Session.Results) != 2 || tr.Session.Results[1].Outcome != "L" || tr.Summary() != "1W-1L" {
		t.Fatalf("bad session results: %+v", tr.Session.Results)
	}
	if tr.Session.Results[0].MatchKey == tr.Session.Results[1].MatchKey {
		t.Fatal("two matches share a key")
	}
}
func TestGameEndIgnoreNonFinalAndCaseInsensitive(t *testing.T) {
	tr := newSessionTracker(time.Now())
	tr.Observe(testMatch(t, 25, ""), time.Now())
	tr.Observe(testMatch(t, 45, "Canceled"), time.Now().Add(20*time.Second))
	if len(tr.Session.Results) != 0 {
		t.Fatal("unexpected record")
	}
	tr.Observe(testMatch(t, 50, "lOsE"), time.Now().Add(25*time.Second))
	if len(tr.Session.Results) != 1 || tr.Session.Results[0].Outcome != "L" {
		t.Fatal("expected loss")
	}
}
func TestRestartCompanionResetsSession(t *testing.T) {
	now := time.Now()
	a := newSessionTracker(now)
	a.Observe(testMatch(t, 100, ""), now)
	a.Observe(testMatch(t, 200, "Win"), now.Add(100*time.Second))
	b := newSessionTracker(now.Add(time.Second))
	if a.Session.ID == b.Session.ID || len(b.Session.Results) != 0 {
		t.Fatal("new session did not reset")
	}
}

func TestStartingAfterGameAlreadyEndedDoesNotBackfill(t *testing.T) {
	now := time.Now()
	tr := newSessionTracker(now)
	tr.Observe(testMatch(t, 1200, "Win"), now)
	tr.Observe(testMatch(t, 1200, "Win"), now.Add(5*time.Second))
	if len(tr.Session.Results) != 0 {
		t.Fatal("game that ended before companion start was counted")
	}
	tr.Observe(testMatch(t, 15, ""), now.Add(60*time.Second))
	tr.Observe(testMatch(t, 200, "Lose"), now.Add(245*time.Second))
	if len(tr.Session.Results) != 1 || tr.Session.Results[0].Outcome != "L" {
		t.Fatal("newly completed game not counted")
	}
}

func TestSessionCapturesRealActivePlayerDetails(t *testing.T) {
	now := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	tracker := newSessionTracker(now)
	raw := map[string]any{
		"gameData":     map[string]any{"gameTime": float64(1500)},
		"activePlayer": map[string]any{"riotId": "Viewer#NA1"},
		"allPlayers": []any{
			map[string]any{"riotId": "Viewer#NA1", "championName": "Jhin", "team": "ORDER", "scores": map[string]any{"kills": float64(8), "deaths": float64(3), "assists": float64(11), "creepScore": float64(210)}},
			map[string]any{"riotId": "Support#NA1", "championName": "Braum", "team": "ORDER", "scores": map[string]any{"kills": float64(2)}},
			map[string]any{"riotId": "Enemy#NA1", "championName": "Lux", "team": "CHAOS", "scores": map[string]any{"kills": float64(12)}},
		},
		"events": map[string]any{"Events": []any{}},
	}
	tracker.Observe(raw, now)
	raw["gameData"] = map[string]any{"gameTime": float64(1505)}
	raw["events"] = map[string]any{"Events": []any{map[string]any{"EventName": "GameEnd", "Result": "Win"}}}
	tracker.Observe(raw, now.Add(5*time.Second))
	if len(tracker.Session.Results) != 1 {
		t.Fatal("expected match result")
	}
	d := tracker.Session.Results[0].Details
	if d == nil || d.Champion != "Jhin" || d.Kills != 8 || d.Deaths != 3 || d.Assists != 11 || d.CS != 210 || d.TeamKills != 10 || d.DurationSeconds != 1505 {
		t.Fatalf("wrong details: %+v", d)
	}
	tracker.Observe(raw, now.Add(6*time.Second))
	if len(tracker.Session.Results) != 1 {
		t.Fatal("duplicate GameEnd")
	}
}

func TestSessionLeavesDetailsUnavailableIfActivePlayerUnknown(t *testing.T) {
	now := time.Now()
	tracker := newSessionTracker(now)
	raw := testMatch(t, 15, "")
	tracker.Observe(raw, now)
	raw = testMatch(t, 100, "Lose")
	tracker.Observe(raw, now.Add(85*time.Second))
	if len(tracker.Session.Results) != 1 || tracker.Session.Results[0].Details != nil {
		t.Fatal("must not guess missing active player")
	}
}
