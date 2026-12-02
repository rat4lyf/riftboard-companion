package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func historyRowForTest(id float64, when time.Time, winner bool, participantCount int, includeIdentities bool) map[string]any {
	participants := []any{}
	identities := []any{}
	for i := 1; i <= participantCount; i++ {
		account := "other"
		if i == participantCount {
			account = "current-account"
		}
		participants = append(participants, map[string]any{"participantId": float64(i), "puuid": account, "stats": map[string]any{"win": winner}})
		if includeIdentities {
			identities = append(identities, map[string]any{"participantId": float64(i), "player": map[string]any{"puuid": account}})
		}
	}
	return map[string]any{"gameId": id, "gameCreation": float64(when.UnixMilli()), "gameDuration": float64(1200), "participantIdentities": identities, "participants": participants}
}

func TestV1416AuthenticatedCurrentSummonerSummaryWithoutIdentityList(t *testing.T) {
	now := time.Now().UTC()
	row := historyRowForTest(99110, now.Add(-20*time.Minute), true, 1, false)
	payload := map[string]any{"games": map[string]any{"games": []any{row}}}
	parsed := parseVerifiedHistoryForSummoner(payload, nil)
	if len(parsed) != 1 || parsed[0].Outcome != "W" {
		t.Fatalf("should decode LCU current-summoner summary: %+v", parsed)
	}
}

func TestV1416TenPersonHistoryMatchesCurrentAccountWithoutIdentities(t *testing.T) {
	now := time.Now().UTC()
	row := historyRowForTest(99111, now.Add(-20*time.Minute), false, 10, false)
	payload := map[string]any{"games": map[string]any{"games": []any{row}}}
	parsed := parseVerifiedHistoryForSummoner(payload, map[string]any{"puuid": "current-account"})
	if len(parsed) != 1 || parsed[0].Outcome != "L" {
		t.Fatalf("should decode participant-embedded PUUID: %+v", parsed)
	}
	if len(parseVerifiedHistoryForSummoner(payload, nil)) != 0 {
		t.Fatal("should not choose random one of ten players")
	}
}

func TestV1416HistoryWithoutTimestampRequiresExactGameID(t *testing.T) {
	now := time.Now().UTC()
	tracker := newSessionTracker(now.Add(-20 * time.Minute))
	tracker.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(660)}}, now)
	tracker.currentGameID = "99112"
	row := historyRowForTest(99112, now, true, 1, false)
	delete(row, "gameCreation")
	parsed := parseVerifiedHistoryForSummoner(map[string]any{"games": map[string]any{"games": []any{row}}}, nil)
	if len(parsed) != 1 || !parsed[0].CreatedAt.IsZero() {
		t.Fatalf("expected ID-only history record: %+v", parsed)
	}
	if n := tracker.ObserveHistory(parsed, now.Add(20*time.Second)); n != 1 {
		t.Fatalf("exact ID should match without creation: %d", n)
	}
	unknown := newSessionTracker(now.Add(-20 * time.Minute))
	unknown.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(660)}}, now)
	if n := unknown.ObserveHistory(parsed, now.Add(20*time.Second)); n != 0 {
		t.Fatalf("must not associate missing-time record without ID: %d", n)
	}
}

func TestV1416CrashAndRestoreUnresolvedThenReconcile(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	now := time.Now().UTC().Truncate(time.Second)
	tracker := newSessionTracker(now.Add(-15 * time.Minute))
	tracker.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(620)}}, now)
	key := tracker.currentMatchKey
	tracker.currentGameID = "881234"
	if err := tracker.saveRecoveryState(); err != nil {
		t.Fatalf("save: %v", err)
	}
	restored, ok := restoreSessionTracker(now.Add(25 * time.Second))
	if !ok || restored.currentMatchKey != key || restored.currentGameID != "881234" || !restored.sawOngoingGame {
		t.Fatalf("lost an interrupted match: %+v", restored)
	}
	if n := restored.ObserveHistory(nil, now.Add(35*time.Second)); n != 0 || len(restored.Session.Results) != 0 {
		t.Fatal("must wait for Riot, not guess loss")
	}
	result := VerifiedMatch{ID: "881234", CreatedAt: now.Add(-10 * time.Minute), Duration: 1200, Outcome: "L"}
	if n := restored.ObserveHistory([]VerifiedMatch{result}, now.Add(40*time.Second)); n != 1 {
		t.Fatalf("should recover match after Riot confirms: %d", n)
	}
	if err := restored.saveRecoveryState(); err != nil {
		t.Fatal(err)
	}
	again, ok := restoreSessionTracker(now.Add(45 * time.Second))
	if !ok || len(again.Session.Results) != 1 || again.Session.Results[0].Outcome != "L" || again.Session.Results[0].MatchKey != key {
		t.Fatalf("lost recovered result: %+v", again.Session.Results)
	}
	if n := again.ObserveHistory([]VerifiedMatch{result}, now.Add(50*time.Second)); n != 0 {
		t.Fatal("duplicate result after restarting")
	}
}

func TestV1416PendingPriorGameSurvivesNewGameAndRestart(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	now := time.Now().UTC().Truncate(time.Second)
	tr := newSessionTracker(now.Add(-20 * time.Minute))
	tr.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(700)}}, now)
	oldKey := tr.currentMatchKey
	tr.currentGameID = "1911"
	tr.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(10)}}, now.Add(4*time.Minute))
	if len(tr.pending) != 1 || tr.pending[0].key != oldKey {
		t.Fatal("first match not parked")
	}
	if err := tr.saveRecoveryState(); err != nil {
		t.Fatal(err)
	}
	r, ok := restoreSessionTracker(now.Add(5 * time.Minute))
	if !ok || len(r.pending) != 1 {
		t.Fatal("pending match not retained")
	}
	m := VerifiedMatch{ID: "1911", Outcome: "W", Duration: 1000, CreatedAt: now.Add(-11 * time.Minute)}
	if n := r.ObserveHistory([]VerifiedMatch{m}, now.Add(5*time.Minute)); n != 1 || r.Session.Results[0].MatchKey != oldKey {
		t.Fatalf("not reconciled: %d %+v", n, r.Session.Results)
	}
	if len(r.pending) != 0 {
		t.Fatal("resolved pending match not cleared")
	}
}

func TestV1416SanitizedResultDiagnostic(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	tr := newSessionTracker(time.Now())
	tr.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(10)}}, time.Now())
	tr.currentGameID = "private-match-id"
	d := &ResultRecoveryDiagnostic{HistoryChecks: 2, HistoryLastError: "lockfile_not_found"}
	d.Write(tr)
	b, err := os.ReadFile(filepath.Join(os.Getenv("LOCALAPPDATA"), "Riftboard", "match-result-diagnostic.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) == "" || containsSecret(string(b), "private-match-id") {
		t.Fatal("diagnostic includes game identity or is empty")
	}
	var parsed map[string]any
	if json.Unmarshal(b, &parsed) != nil || parsed["exactGameIdAvailable"] != true {
		t.Fatalf("bad diagnostic: %s", b)
	}
}
func containsSecret(s, secret string) bool {
	return len(secret) > 0 && len(s) > 0 && len(secret) > 3 && containsString(s, secret)
}
func containsString(s, substr string) bool {
	if len(substr) > len(s) {
		return false
	}
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func TestV1416ZeroParticipantIdInAuthenticatedSinglePlayerSummary(t *testing.T) {
	row := historyRowForTest(99113, time.Now().Add(-time.Minute), true, 1, false)
	object(list(row["participants"])[0])["participantId"] = float64(0)
	matches := parseVerifiedHistoryForSummoner(map[string]any{"games": map[string]any{"games": []any{row}}}, nil)
	if len(matches) != 1 || matches[0].Outcome != "W" {
		t.Fatalf("single local participant 0 should be accepted: %+v", matches)
	}
}
