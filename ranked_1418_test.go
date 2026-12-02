package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func Test1418GameEndRankBackfilledFromAuthenticatedHistory(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	tr := newSessionTracker(now.Add(-time.Hour))
	tr.ObserveRankedStats(rankPayload("EMERALD", "I", 15, soloQueue))
	// Game client provides the W/L, but no ranked queue ID or LCU gameflow.
	started := now.Add(-30 * time.Minute)
	tr.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(400)}}, started.Add(400*time.Second))
	tr.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(1770)}, "events": map[string]any{"Events": []any{map[string]any{"EventName": "GameEnd", "Result": "Win"}}}}, now)
	if len(tr.Session.Results) != 1 || tr.Session.Rank != nil || !tr.HasUnknownCompletedQueues() {
		t.Fatalf("prehistory %+v", tr.Session)
	}
	rows := []VerifiedMatch{{ID: "987654", Outcome: "W", QueueID: 420, CreatedAt: started.Add(-30 * time.Second), Duration: 1800}}
	if n := tr.ReconcileCompletedQueues(rows); n != 1 {
		t.Fatalf("not backfilled: %d", n)
	}
	if tr.Session.Rank == nil || tr.Session.Rank.RankedGames != 1 {
		t.Fatalf("rank missing: %+v", tr.Session.Rank)
	}
	tr.ObserveRankedStats(rankPayload("EMERALD", "I", 32, soloQueue))
	if tr.Session.Rank.LPChange == nil || *tr.Session.Rank.LPChange != 17 {
		t.Fatalf("expected +17: %+v", tr.Session.Rank)
	}
	if n := tr.ReconcileCompletedQueues(rows); n != 0 || len(tr.Session.Results) != 1 {
		t.Fatal("should not duplicate result")
	}
}
func Test1418BackfillNeedsUniqueHistoryEvidence(t *testing.T) {
	now := time.Now().UTC()
	tr := newSessionTracker(now.Add(-time.Hour))
	tr.Session.Results = []SessionMatchResult{{MatchKey: randomID(), Outcome: "W", CompletedAt: now.UnixMilli()}}
	tr.ObserveRankedStats(rankPayload("GOLD", "II", 5, soloQueue))
	if _, ok := tr.rankBaselines[soloQueue]; ok {
		t.Fatal("incomplete game should not define false LP baseline")
	}
	rows := []VerifiedMatch{
		{ID: "1", Outcome: "W", QueueID: 420, CreatedAt: now.Add(-25 * time.Minute), Duration: 1500},
		{ID: "2", Outcome: "W", QueueID: 430, CreatedAt: now.Add(-25 * time.Minute), Duration: 1500},
	}
	if tr.ReconcileCompletedQueues(rows) != 0 || tr.Session.Results[0].QueueID != 0 {
		t.Fatal("guessed queue from ambiguous history")
	}
}
func Test1418LateGameflowQueueAfterGameEnd(t *testing.T) {
	now := time.Now().UTC()
	tr := newSessionTracker(now)
	tr.ObserveRankedStats(rankPayload("SILVER", "IV", 48, soloQueue))
	tr.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(200)}}, now.Add(time.Minute))
	tr.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(600)}, "events": map[string]any{"Events": []any{map[string]any{"EventName": "GameEnd", "Result": "Lose"}}}}, now.Add(8*time.Minute))
	if tr.Session.Rank != nil {
		t.Fatal("no queue yet")
	}
	tr.ObserveGameflow(map[string]any{"phase": "EndOfGame", "gameData": map[string]any{"queue": map[string]any{"id": float64(420)}}})
	if tr.Session.Rank == nil || tr.Session.Results[0].QueueID != 420 {
		t.Fatalf("late queue failed: %+v", tr.Session)
	}
}
func Test1418PrivateQueueAssociationSurvivesRestart(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	now := time.Now().UTC().Truncate(time.Second)
	tr := newSessionTracker(now.Add(-time.Hour))
	tr.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(1000), "gameId": float64(919191)}}, now.Add(-12*time.Minute))
	tr.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(1600)}, "events": map[string]any{"Events": []any{map[string]any{"EventName": "GameEnd", "Result": "Win"}}}}, now)
	if e := tr.saveRecoveryState(); e != nil {
		t.Fatal(e)
	}
	restored, ok := restoreSessionTracker(now.Add(time.Minute))
	if !ok {
		t.Fatal("restore failed")
	}
	if restored.completedGameIDs[restored.Session.Results[0].MatchKey] != "919191" {
		t.Fatal("lost game association")
	}
	rows := []VerifiedMatch{{ID: "919191", Outcome: "W", QueueID: 420}}
	if restored.ReconcileCompletedQueues(rows) != 1 {
		t.Fatal("exact-ID backfill failed")
	}
}
func Test1418RankDiagnosticDoesNotLeakIdentifiers(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	tr := newSessionTracker(time.Now().UTC())
	tr.completedGameIDs["123"] = "secret-id-441"
	tr.Session.Results = []SessionMatchResult{{MatchKey: randomID(), Outcome: "W", CompletedAt: time.Now().UnixMilli(), QueueID: 0}}
	d := &RankDiagnostic{}
	d.RecordRead("unavailable", os.ErrNotExist, nil)
	d.Write(tr)
	dir, _ := dataDir()
	b, e := os.ReadFile(filepath.Join(dir, "rank-diagnostic.json"))
	if e != nil {
		t.Fatal(e)
	}
	var parsed map[string]any
	if e = json.Unmarshal(b, &parsed); e != nil {
		t.Fatal(e)
	}
	if parsed["reason"] != "completed_games_missing_queue_metadata" {
		t.Fatalf("bad explanation %s", b)
	}
	if string(b) == "" || containsSecret(string(b), "secret-id-441") {
		t.Fatal("private match identifier leaked")
	}
}
