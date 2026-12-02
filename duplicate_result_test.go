package main

import (
	"testing"
	"time"
)

// A frame of League's live data for the session tracker.
func frame(gameTime float64, started bool, end string) map[string]any {
	events := []any{}
	if started {
		events = append(events, map[string]any{"EventName": "GameStart", "EventTime": 0.03})
	}
	if end != "" {
		events = append(events, map[string]any{"EventName": "GameEnd", "Result": end})
	}
	return map[string]any{
		"gameData":     map[string]any{"gameTime": gameTime, "queueId": float64(420)},
		"activePlayer": map[string]any{"riotId": "Me#NA1"},
		"allPlayers": []any{map[string]any{"riotId": "Me#NA1", "championName": "Zeri", "team": "ORDER",
			"scores": map[string]any{"kills": float64(3), "deaths": float64(5), "assists": float64(4), "creepScore": float64(180)}}},
		"events": map[string]any{"Events": events},
	}
}

// What main.go does each poll (1.5.10): the loading screen is not tracked.
func observeLikeCompanion(tr *SessionTracker, raw map[string]any, at time.Time) {
	if matchHasStarted(raw) {
		tr.Observe(raw, at)
	}
}

// The reported bug: a long loading screen left a stats-less "match" behind, and the
// match-history check later filled it with the real game's result (a second loss).
func TestLongLoadingScreenDoesNotCreateAPhantomResult(t *testing.T) {
	t0 := time.Now().UTC().Add(-time.Hour)
	tr := newSessionTracker(t0.Add(-time.Hour))
	// 4-minute loading screen: League's API is up, clock at 0, no GameStart yet.
	for s := 0; s <= 240; s += 10 {
		observeLikeCompanion(tr, frame(0, false, ""), t0.Add(time.Duration(s)*time.Second))
	}
	start := t0.Add(241 * time.Second)
	for g := 1.0; g <= 1500; g += 60 {
		observeLikeCompanion(tr, frame(g, true, ""), start.Add(time.Duration(g)*time.Second))
	}
	end := start.Add(1501 * time.Second)
	observeLikeCompanion(tr, frame(1501, true, "Lose"), end)
	if tr.Summary() != "0W-1L" || tr.Session.Results[0].Details == nil || tr.Session.Results[0].Details.Champion != "Zeri" {
		t.Fatalf("Zeri game not recorded properly: %s %+v", tr.Summary(), tr.Session.Results)
	}
	if len(tr.pending) != 0 {
		t.Fatalf("loading screen left %d unfinished match(es) behind", len(tr.pending))
	}
	// Match history later reports the same game: nothing new may be added.
	row := VerifiedMatch{ID: "5550001", CreatedAt: t0, Duration: 1501, Outcome: "L", QueueID: 420}
	if n := tr.ObserveHistory([]VerifiedMatch{row}, end.Add(time.Minute)); n != 0 || tr.Summary() != "0W-1L" {
		t.Fatalf("history recounted the game: added %d, now %s", n, tr.Summary())
	}
}

// Even if an unfinished entry exists (older saved state), history must not reuse a
// game that is already counted, with or without a known game ID.
func TestHistoryNeverRecountsACountedGame(t *testing.T) {
	for _, withID := range []bool{true, false} {
		now := time.Now().UTC()
		tr := newSessionTracker(now.Add(-2 * time.Hour))
		created := now.Add(-40 * time.Minute)
		zeriStart := created.Add(3 * time.Minute)
		tr.Session.Results = append(tr.Session.Results, SessionMatchResult{MatchKey: "zeri", Outcome: "L", CompletedAt: now.Add(-10 * time.Minute).UnixMilli(), Details: &SessionMatchDetails{Champion: "Zeri"}, QueueID: 420})
		tr.seen["zeri"] = true
		id := ""
		if withID {
			id = "5550001"
		}
		tr.rememberCompletedMatch("zeri", id, zeriStart)
		// leftover loading-screen entry
		tr.pending = append(tr.pending, UnresolvedMatch{key: "ghost", start: created, lastSeen: created.Add(3 * time.Minute)})
		row := VerifiedMatch{ID: "5550001", CreatedAt: created, Duration: 1800, Outcome: "L", QueueID: 420}
		if n := tr.ObserveHistory([]VerifiedMatch{row}, now); n != 0 || tr.Summary() != "0W-1L" {
			t.Fatalf("withID=%v: recounted (added %d, %s)", withID, n, tr.Summary())
		}
	}
}

func TestPostGameResultForAnAlreadyCountedGameIDIsIgnored(t *testing.T) {
	now := time.Now().UTC()
	tr := newSessionTracker(now.Add(-time.Hour))
	tr.Session.Results = append(tr.Session.Results, SessionMatchResult{MatchKey: "zeri", Outcome: "L", Details: &SessionMatchDetails{Champion: "Zeri"}})
	tr.seen["zeri"] = true
	tr.rememberCompletedMatch("zeri", "5550001", now.Add(-30*time.Minute))
	tr.currentMatchKey, tr.currentGameID, tr.sawOngoingGame = "other", "5550001", true
	if tr.finishVerifiedResult("L", now) || tr.Summary() != "0W-1L" {
		t.Fatalf("same Riot game counted twice: %s", tr.Summary())
	}
}

func TestSavedDuplicateIsRemovedOnStartup(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	now := time.Now().UTC()
	old := newSessionTracker(now.Add(-3 * time.Hour))
	add := func(key, outcome string, details *SessionMatchDetails, id string, start time.Time) {
		old.Session.Results = append(old.Session.Results, SessionMatchResult{MatchKey: key, Outcome: outcome, Details: details, QueueID: 420, CompletedAt: start.Add(30 * time.Minute).UnixMilli()})
		old.seen[key] = true
		old.rememberCompletedMatch(key, id, start)
	}
	base := now.Add(-2 * time.Hour)
	add("g1", "W", &SessionMatchDetails{Champion: "Qiyana"}, "1", base)
	add("g2", "L", &SessionMatchDetails{Champion: "Zeri"}, "2", base.Add(40*time.Minute))
	add("ghost", "L", nil, "2", base.Add(38*time.Minute)) // same game, no stats
	if err := old.saveRecoveryState(); err != nil {
		t.Fatal(err)
	}
	restored, ok := restoreSessionTracker(now)
	if !ok || restored.Summary() != "1W-1L" || len(restored.Session.Results) != 2 {
		t.Fatalf("duplicate not removed on startup: %s %+v", restored.Summary(), restored.Session.Results)
	}
	if restored.Session.Results[1].Details == nil || restored.Session.Results[1].Details.Champion != "Zeri" {
		t.Fatal("the copy with match stats must be kept")
	}
}

func TestRealBackToBackGamesAreNeverMerged(t *testing.T) {
	now := time.Now().UTC()
	tr := newSessionTracker(now.Add(-3 * time.Hour))
	start := now.Add(-time.Hour)
	// A remake (both losses, both without stats in streamer mode), the next game 6 min later.
	for i, s := range []time.Time{start, start.Add(6 * time.Minute)} {
		key := []string{"remake", "next"}[i]
		tr.Session.Results = append(tr.Session.Results, SessionMatchResult{MatchKey: key, Outcome: "L"})
		tr.rememberCompletedMatch(key, "", s)
	}
	if n := tr.RemoveDuplicateResults(); n != 0 || tr.Summary() != "0W-2L" {
		t.Fatalf("distinct games merged (%d): %s", n, tr.Summary())
	}
	// Different game IDs never merge, however close.
	tr2 := newSessionTracker(now)
	for _, k := range []string{"a", "b"} {
		tr2.Session.Results = append(tr2.Session.Results, SessionMatchResult{MatchKey: k, Outcome: "L"})
		tr2.rememberCompletedMatch(k, "id-"+k, start)
	}
	if n := tr2.RemoveDuplicateResults(); n != 0 {
		t.Fatal("results with different game IDs merged")
	}
}
