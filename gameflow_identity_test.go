package main

import (
	"testing"
	"time"
)

func identityGameflow(phase, id string, queue int) map[string]any {
	return map[string]any{"phase": phase, "gameData": map[string]any{
		"gameId": id, "queue": map[string]any{"id": queue},
	}}
}

func TestGameflowNextMatchDoesNotReclassifyPreviousResult(t *testing.T) {
	now := time.Now().UTC()
	tr := newSessionTracker(now)
	tr.Observe(testMatch(t, 30, ""), now)
	tr.currentGameID = "111"
	tr.Observe(testMatch(t, 90, "Win"), now.Add(time.Minute))
	tr.ObserveGameflow(identityGameflow("InProgress", "222", 420))
	if tr.currentGameID != "111" || tr.currentQueueID != 0 || tr.Session.Results[0].QueueID != 0 {
		t.Fatalf("next game rewrote previous metadata: game=%s queue=%d result=%+v", tr.currentGameID, tr.currentQueueID, tr.Session.Results[0])
	}
	// The next ranked match can activate the footer without counting the
	// completed match as ranked or assigning its queue prematurely.
	if tr.startedRankedQueue != soloQueue {
		t.Fatal("verified next ranked start did not activate ranked session")
	}
}

func TestGameflowDifferentMatchDoesNotOverwriteUnresolvedQueue(t *testing.T) {
	now := time.Now().UTC()
	tr := newSessionTracker(now)
	tr.Observe(testMatch(t, 30, ""), now)
	tr.currentGameID = "111"
	tr.currentQueueID = 430
	tr.ObserveGameflow(identityGameflow("InProgress", "222", 420))
	if tr.currentGameID != "111" || tr.currentQueueID != 430 {
		t.Fatalf("next game rewrote unresolved match: game=%s queue=%d", tr.currentGameID, tr.currentQueueID)
	}
}

func TestGameflowMatchingIDRecoversLateCompletedQueue(t *testing.T) {
	for _, phase := range []string{"EndOfGame", "InProgress"} {
		t.Run(phase, func(t *testing.T) {
			now := time.Now().UTC()
			tr := newSessionTracker(now)
			tr.Observe(testMatch(t, 30, ""), now)
			tr.currentGameID = "111"
			tr.Observe(testMatch(t, 90, "Win"), now.Add(time.Minute))
			tr.ObserveGameflow(identityGameflow(phase, "111", 420))
			if tr.Session.Results[0].QueueID != 420 || tr.currentGameID != "111" {
				t.Fatalf("matching late metadata was lost: %+v", tr.Session.Results[0])
			}
		})
	}
}

func TestGameflowActiveWithoutIDDoesNotReclassifyCompletedMatch(t *testing.T) {
	now := time.Now().UTC()
	tr := newSessionTracker(now)
	tr.Observe(testMatch(t, 30, ""), now)
	tr.Observe(testMatch(t, 90, "Win"), now.Add(time.Minute))
	tr.ObserveGameflow(identityGameflow("InProgress", "", 420))
	if tr.Session.Results[0].QueueID != 0 || tr.currentQueueID != 0 {
		t.Fatal("ambiguous active game reclassified previous result")
	}
}
