package main

import (
	"testing"
	"time"
)

func rankPayload(tier, division string, lp float64, queue string) map[string]any {
	return map[string]any{"queueMap": map[string]any{queue: map[string]any{"tier": tier, "division": division, "leaguePoints": lp}}}
}

func rankedLive(t *SessionTracker, id float64, queueID float64, now time.Time) {
	t.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(300)}}, now)
	t.ObserveGameflow(map[string]any{"phase": "InProgress", "gameData": map[string]any{"gameId": id, "queue": map[string]any{"id": queueID}}})
}

func Test1417RankedFooterAppearsOnlyAfterVerifiedRankedResult(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	tr := newSessionTracker(now)
	tr.ObserveRankedStats(rankPayload("EMERALD", "I", 21, soloQueue))
	if tr.Session.Rank != nil {
		t.Fatal("rank should be hidden before a ranked session game")
	}
	rankedLive(tr, 123456, 420, now.Add(5*time.Minute))
	if tr.currentQueueID != 420 || tr.currentGameID != "123456" {
		t.Fatalf("gameflow metadata %+v", tr)
	}
	tr.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(1800)}, "events": map[string]any{"Events": []any{map[string]any{"EventName": "GameEnd", "Result": "Win"}}}}, now.Add(30*time.Minute))
	if tr.Session.Rank == nil || tr.Session.Rank.RankedGames != 1 {
		t.Fatalf("no ranked session after confirmed result: %+v", tr.Session.Rank)
	}
	tr.ObserveRankedStats(rankPayload("EMERALD", "I", 39, soloQueue))
	r := tr.Session.Rank
	if r == nil || r.Tier != "EMERALD" || r.Division != "I" || r.LeaguePoints != 39 || r.LPChange == nil || *r.LPChange != 18 {
		t.Fatalf("wanted emerald I 39 +18, got %+v", r)
	}
}

func Test1417UnrankedOnlySessionKeepsStartTime(t *testing.T) {
	now := time.Now().UTC()
	tr := newSessionTracker(now)
	tr.ObserveRankedStats(rankPayload("MASTER", "", 350, soloQueue))
	rankedLive(tr, 98765, 430, now.Add(time.Minute))
	tr.Observe(map[string]any{"gameData": map[string]any{"gameTime": float64(2000)}, "events": map[string]any{"Events": []any{map[string]any{"EventName": "GameEnd", "Result": "Lose"}}}}, now.Add(40*time.Minute))
	if tr.Session.Rank != nil {
		t.Fatalf("unranked game must not reveal rank: %+v", tr.Session.Rank)
	}
}

func Test1417PromotionsDemotionsAndApexLP(t *testing.T) {
	for _, tc := range []struct {
		name string
		from RankSnapshot
		to   RankSnapshot
		want int
	}{
		{"emerald-to-diamond", RankSnapshot{Tier: "EMERALD", Division: "I", LeaguePoints: 96}, RankSnapshot{Tier: "DIAMOND", Division: "IV", LeaguePoints: 18}, 22},
		{"diamond-to-master", RankSnapshot{Tier: "DIAMOND", Division: "I", LeaguePoints: 98}, RankSnapshot{Tier: "MASTER", Division: "", LeaguePoints: 5}, 7},
		{"master-to-gm", RankSnapshot{Tier: "MASTER", LeaguePoints: 655}, RankSnapshot{Tier: "GRANDMASTER", LeaguePoints: 690}, 35},
		{"master-loss", RankSnapshot{Tier: "MASTER", LeaguePoints: 655}, RankSnapshot{Tier: "MASTER", LeaguePoints: 632}, -23},
		{"gold-demotion", RankSnapshot{Tier: "GOLD", Division: "IV", LeaguePoints: 2}, RankSnapshot{Tier: "SILVER", Division: "I", LeaguePoints: 80}, -22},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, ok := rankTotalLP(tc.from)
			if !ok {
				t.Fatal("invalid initial")
			}
			b, ok := rankTotalLP(tc.to)
			if !ok {
				t.Fatal("invalid current")
			}
			if got := b - a; got != tc.want {
				t.Fatalf("wanted %d, got %d", tc.want, got)
			}
		})
	}
}

func Test1417MissingBeforeGameBaselineDoesNotInventLPGain(t *testing.T) {
	tr := newSessionTracker(time.Now())
	tr.Session.Results = append(tr.Session.Results, SessionMatchResult{MatchKey: randomID(), Outcome: "L", QueueID: 420, CompletedAt: time.Now().UnixMilli()})
	tr.ObserveRankedStats(rankPayload("DIAMOND", "III", 44, soloQueue))
	if tr.Session.Rank == nil || tr.Session.Rank.LPChange != nil {
		t.Fatalf("do not manufacture zero baseline: %+v", tr.Session.Rank)
	}
}

func Test1417PersistRankBaselineAndHistoryQueueAfterCrash(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	now := time.Now().UTC().Truncate(time.Second)
	tr := newSessionTracker(now)
	tr.ObserveRankedStats(rankPayload("PLATINUM", "II", 70, soloQueue))
	rankedLive(tr, 885511, 420, now.Add(time.Minute))
	if e := tr.saveRecoveryState(); e != nil {
		t.Fatal(e)
	}
	restored, ok := restoreSessionTracker(now.Add(3 * time.Minute))
	if !ok || restored.currentQueueID != 420 {
		t.Fatalf("lost queue metadata %d, restored=%t", restored.currentQueueID, ok)
	}
	match := VerifiedMatch{ID: "885511", QueueID: 420, Outcome: "W", CreatedAt: now.Add(time.Minute), Duration: 1450}
	if n := restored.ObserveHistory([]VerifiedMatch{match}, now.Add(32*time.Minute)); n != 1 {
		t.Fatalf("history recovery %d", n)
	}
	restored.ObserveRankedStats(rankPayload("PLATINUM", "II", 94, soloQueue))
	if restored.Session.Rank == nil || restored.Session.Rank.LPChange == nil || *restored.Session.Rank.LPChange != 24 {
		t.Fatalf("lost baseline: %+v", restored.Session.Rank)
	}
	if e := restored.saveRecoveryState(); e != nil {
		t.Fatal(e)
	}
	again, ok := restoreSessionTracker(now.Add(32 * time.Minute))
	if !ok || again.Session.Rank == nil || *again.Session.Rank.LPChange != 24 {
		t.Fatalf("failed rank restore: %+v", again.Session.Rank)
	}
}

func Test1417HistoryQueueIdParsed(t *testing.T) {
	game := historyRowForTest(876543, time.Now().UTC().Add(-20*time.Minute), true, 1, false)
	game["queueId"] = float64(420)
	history := map[string]any{"games": map[string]any{"games": []any{game}}}
	rows := parseVerifiedHistoryForSummoner(history, nil)
	if len(rows) != 1 || rows[0].QueueID != 420 {
		t.Fatalf("history queue ignored: %+v", rows)
	}
}
