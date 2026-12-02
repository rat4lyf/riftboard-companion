package main

import (
	"testing"
	"time"
)

func Test1419ShowRankBeforeAnyGameCompletes(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	tr := newSessionTracker(now)
	tr.ObserveRankedStats(rankPayload("EMERALD", "I", 39, soloQueue))
	if tr.Session.Rank != nil {
		t.Fatal("an existing ranked account should not change a no-game session")
	}
	// League Client is InProgress, and the game API has not opened yet.
	tr.ObserveGameflow(map[string]any{"phase": "InProgress", "gameData": map[string]any{"queue": map[string]any{"id": float64(420)}, "gameId": float64(123456)}})
	if tr.Session.Rank == nil || tr.Session.Rank.RankedGames != 0 || tr.Session.Rank.LeaguePoints != 39 || tr.Session.Rank.LPChange == nil || *tr.Session.Rank.LPChange != 0 {
		t.Fatalf("rank should render during first ranked game, before a result: %+v", tr.Session.Rank)
	}
	if len(tr.Session.Results) != 0 {
		t.Fatal("do not manufacture a completed W/L")
	}
	if tr.currentQueueID != 420 {
		t.Fatalf("lost pre-live queue: %d", tr.currentQueueID)
	}
	// The first live-client snapshot initializes a game; keep the queue.
	tr.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(40)}}, now.Add(2*time.Minute))
	if tr.currentQueueID != 420 || tr.startedRankedQueue != soloQueue {
		t.Fatalf("lost queue on game start: %+v", tr)
	}
	tr.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(1600)}, "events": map[string]any{"Events": []any{map[string]any{"EventName": "GameEnd", "Result": "Win"}}}}, now.Add(28*time.Minute))
	if len(tr.Session.Results) != 1 || tr.Session.Rank == nil || tr.Session.Rank.RankedGames != 1 {
		t.Fatal("result did not transition to ranked history")
	}
	tr.ObserveRankedStats(rankPayload("EMERALD", "I", 57, soloQueue))
	if tr.Session.Rank.LPChange == nil || *tr.Session.Rank.LPChange != 18 {
		t.Fatalf("wrong LP: %+v", tr.Session.Rank)
	}
}

func Test1419NoRankForLobbyChampSelectNormalOrStaleEnd(t *testing.T) {
	now := time.Now().UTC()
	tr := newSessionTracker(now)
	tr.ObserveRankedStats(rankPayload("DIAMOND", "II", 65, soloQueue))
	for _, phase := range []string{"Lobby", "Matchmaking", "ChampSelect", "EndOfGame", "WaitingForStats"} {
		tr.ObserveGameflow(map[string]any{"phase": phase, "gameData": map[string]any{"queue": map[string]any{"id": 420}}})
	}
	tr.ObserveGameflow(map[string]any{"phase": "InProgress", "gameData": map[string]any{"queue": map[string]any{"id": 430}}})
	if tr.Session.Rank != nil || tr.startedRankedQueue != "" {
		t.Fatal("non-ranked / pregame phases activated rank")
	}
	// A stale gameEnd snapshot at launch is NOT a new match.
	tr2 := newSessionTracker(now)
	tr2.ObserveRankedStats(rankPayload("DIAMOND", "II", 65, soloQueue))
	tr2.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(1800), "queueId": 420}, "events": map[string]any{"Events": []any{map[string]any{"EventName": "GameEnd", "Result": "Win"}}}}, now)
	if tr2.Session.Rank != nil || len(tr2.Session.Results) != 0 {
		t.Fatal("stale match counted")
	}
}

func Test1419RankedFlexAndMissingBaseline(t *testing.T) {
	now := time.Now().UTC()
	tr := newSessionTracker(now)
	tr.ObserveGameflow(map[string]any{"phase": "InProgress", "gameData": map[string]any{"gameQueueConfigId": 440}})
	if tr.Session.Rank != nil {
		t.Fatal("must not invent rank when LCU ranked-stats are unavailable")
	}
	tr.ObserveRankedStats(rankPayload("PLATINUM", "IV", 48, flexQueue))
	if tr.Session.Rank == nil || tr.Session.Rank.QueueType != flexQueue || tr.Session.Rank.RankedGames != 0 || tr.Session.Rank.LPChange == nil || *tr.Session.Rank.LPChange != 0 {
		t.Fatalf("flex missing: %+v", tr.Session.Rank)
	}
}

func Test1419StartedRankPersistsAfterRestartAndEarlyExit(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	now := time.Now().UTC().Truncate(time.Second)
	tr := newSessionTracker(now)
	tr.ObserveRankedStats(rankPayload("GOLD", "III", 14, soloQueue))
	tr.ObserveGameflow(map[string]any{"phase": "InProgress", "gameData": map[string]any{"queue": map[string]any{"id": 420}}})
	if err := tr.saveRecoveryState(); err != nil {
		t.Fatal(err)
	}
	restored, ok := restoreSessionTracker(now.Add(2 * time.Minute))
	if !ok || restored.Session.Rank == nil || restored.Session.Rank.RankedGames != 0 || restored.startedRankedQueue != soloQueue {
		t.Fatalf("ranked start lost across restart: %+v", restored)
	}
	restored.ObserveGameflow(map[string]any{"phase": "EndOfGame", "gameData": map[string]any{"queue": map[string]any{"id": 420}}})
	if restored.Session.Rank == nil {
		t.Fatal("rank vanished on game exit")
	}
	restored.ObserveRankedStats(rankPayload("GOLD", "III", 33, soloQueue))
	if restored.Session.Rank == nil || restored.Session.Rank.LPChange == nil || *restored.Session.Rank.LPChange != 19 {
		t.Fatal("rank snapshot was lost")
	}
}

func Test1419ActiveClientCanProvideQueueWithoutLCUGameflow(t *testing.T) {
	now := time.Now().UTC()
	tr := newSessionTracker(now)
	tr.ObserveRankedStats(rankPayload("SILVER", "II", 27, soloQueue))
	tr.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(25), "queueId": float64(420)}}, now.Add(25*time.Second))
	if tr.Session.Rank == nil || tr.Session.Rank.RankedGames != 0 {
		t.Fatalf("live match ranked queue ignored: %+v", tr.Session.Rank)
	}
}
