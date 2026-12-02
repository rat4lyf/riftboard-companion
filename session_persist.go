package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Session-state is local-only. Persisting unresolved match identifiers allows
// a verified result to arrive *after* the game/League Client crashes or the
// Riftboard worker is restarted. No LCU credentials or player identifiers are
// written to this file.
type savedUnresolvedMatch struct {
	Key      string               `json:"key"`
	GameID   string               `json:"gameId,omitempty"`
	QueueID  int                  `json:"queueId,omitempty"`
	Start    time.Time            `json:"start"`
	LastSeen time.Time            `json:"lastSeen"`
	Details  *SessionMatchDetails `json:"details,omitempty"`
}

type savedSessionState struct {
	Version            int                     `json:"version"`
	Scope              string                  `json:"scope,omitempty"`
	Account            string                  `json:"account,omitempty"`
	SavedAt            time.Time               `json:"savedAt"`
	Session            RiftboardSession        `json:"session"`
	CurrentMatchKey    string                  `json:"currentMatchKey"`
	CurrentGameID      string                  `json:"currentGameId,omitempty"`
	CurrentQueueID     int                     `json:"currentQueueId,omitempty"`
	StartedRankedQueue string                  `json:"startedRankedQueue,omitempty"`
	RankBaselines      map[string]RankSnapshot `json:"rankBaselines,omitempty"`
	RankLatest         map[string]RankSnapshot `json:"rankLatest,omitempty"`
	CompletedGameIDs   map[string]string       `json:"completedGameIds,omitempty"`
	CompletedStarts    map[string]time.Time    `json:"completedStarts,omitempty"`
	MatchStartEstimate time.Time               `json:"matchStartEstimate"`
	LastGameTime       float64                 `json:"lastGameTime"`
	SawOngoingGame     bool                    `json:"sawOngoingGame"`
	LatestDetails      *SessionMatchDetails    `json:"latestDetails,omitempty"`
	EOGBaselineID      string                  `json:"eogBaselineId,omitempty"`
	EOGBaselineKnown   bool                    `json:"eogBaselineKnown"`
	LastObservedAt     time.Time               `json:"lastObservedAt"`
	Pending            []savedUnresolvedMatch  `json:"pending"`
	SeenKeys           []string                `json:"seenKeys"`
	SeenHistoryIDs     []string                `json:"seenHistoryIds"`
}

func sessionStatePath() string { return sessionStatePathFor("") }

// One file per League account (1.5.5+); "" is the pre-1.5.5 / account-unknown file.
func sessionStatePathFor(account string) string {
	dir, _ := dataDir()
	if account == "" {
		return filepath.Join(dir, "session-recovery-state.json")
	}
	return filepath.Join(dir, "session-recovery-"+account+".json")
}

func recoveryScopeForConfig(c Config) string {
	// Scope local history without persisting a broadcaster ID, URL, or token.
	digest := sha256.Sum256([]byte(c.ChannelID + "\n" + strings.ToLower(c.EBSURL)))
	return hex.EncodeToString(digest[:])
}

func (t *SessionTracker) saveRecoveryState() error {
	if t == nil {
		return nil
	}
	state := savedSessionState{
		Version: 1, Scope: t.recoveryScope, Account: t.account, SavedAt: time.Now().UTC(), Session: t.Session,
		CurrentMatchKey: t.currentMatchKey, CurrentGameID: t.currentGameID, CurrentQueueID: t.currentQueueID,
		StartedRankedQueue: t.startedRankedQueue,
		RankBaselines:      t.rankBaselines, RankLatest: t.rankLatest,
		CompletedGameIDs: t.completedGameIDs, CompletedStarts: t.completedStarts,
		MatchStartEstimate: t.matchStartEstimate, LastGameTime: t.lastGameTime,
		SawOngoingGame: t.sawOngoingGame, LatestDetails: t.latestDetails,
		EOGBaselineID: t.eogBaselineID, EOGBaselineKnown: t.eogBaselineKnown,
		LastObservedAt: t.lastObservedAt,
	}
	for _, p := range t.pending {
		state.Pending = append(state.Pending, savedUnresolvedMatch{Key: p.key, GameID: p.gameID, QueueID: p.queueID, Start: p.start, LastSeen: p.lastSeen, Details: p.details})
	}
	for key, yes := range t.seen {
		if yes {
			state.SeenKeys = append(state.SeenKeys, key)
		}
	}
	for id, yes := range t.seenHistory {
		if yes {
			state.SeenHistoryIDs = append(state.SeenHistoryIDs, id)
		}
	}
	b, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	path := sessionStatePathFor(t.account)
	tmp := path + ".tmp"
	if err = os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	if err = os.Rename(tmp, path); err != nil {
		_ = os.Remove(path) // Windows Rename doesn't overwrite.
		if err = os.Rename(tmp, path); err != nil {
			return err
		}
	}
	return nil
}

func restoreSessionTracker(now time.Time, scope ...string) (*SessionTracker, bool) {
	s := ""
	if len(scope) > 0 {
		s = scope[0]
	}
	return restoreAccountSession(now, s, "")
}

// restoreAccountSession loads today's saved record for one League account ("" = the
// pre-1.5.5 / account-unknown file).
func restoreAccountSession(now time.Time, scope, account string) (*SessionTracker, bool) {
	fresh := newSessionTracker(now)
	fresh.recoveryScope = scope
	fresh.account = account
	b, err := os.ReadFile(sessionStatePathFor(account))
	if err != nil {
		return fresh, false
	}
	var state savedSessionState
	if json.Unmarshal(b, &state) != nil || state.Version != 1 || state.Session.ID == "" || state.Account != account {
		return fresh, false
	}
	// Pre-1.4.23 files have no scope; start fresh once rather than attribute
	// another channel's results to the new configuration.
	if state.Scope != fresh.recoveryScope {
		return fresh, false
	}
	started := time.UnixMilli(state.Session.StartedAt)
	// Resume a same-day streaming session, but never resurrect an abandoned
	// result from a previous calendar day or a future/invalid state.
	if started.After(now.Add(5*time.Minute)) || now.Sub(started) > 36*time.Hour ||
		state.SavedAt.After(now.Add(5*time.Minute)) || now.Sub(state.SavedAt) > 36*time.Hour ||
		started.In(time.Local).YearDay() != now.In(time.Local).YearDay() || started.In(time.Local).Year() != now.In(time.Local).Year() {
		return fresh, false
	}
	fresh.Session = state.Session
	if fresh.Session.Results == nil {
		fresh.Session.Results = []SessionMatchResult{}
	}
	fresh.currentMatchKey = state.CurrentMatchKey
	fresh.currentGameID = state.CurrentGameID
	fresh.currentQueueID = state.CurrentQueueID
	if state.StartedRankedQueue == soloQueue || state.StartedRankedQueue == flexQueue {
		fresh.startedRankedQueue = state.StartedRankedQueue
	}
	if state.RankBaselines != nil && validateRankSnapshots(state.RankBaselines) == nil {
		fresh.rankBaselines = state.RankBaselines
	}
	if state.RankLatest != nil && validateRankSnapshots(state.RankLatest) == nil {
		fresh.rankLatest = state.RankLatest
	}
	for _, r := range fresh.Session.Results {
		if id := state.CompletedGameIDs[r.MatchKey]; id != "" {
			fresh.completedGameIDs[r.MatchKey] = id
		}
		if start := state.CompletedStarts[r.MatchKey]; !start.IsZero() {
			fresh.completedStarts[r.MatchKey] = start
		}
	}
	fresh.matchStartEstimate = state.MatchStartEstimate
	fresh.lastGameTime = state.LastGameTime
	fresh.sawOngoingGame = state.SawOngoingGame
	fresh.latestDetails = state.LatestDetails
	fresh.eogBaselineID = state.EOGBaselineID
	fresh.eogBaselineKnown = state.EOGBaselineKnown
	fresh.lastObservedAt = state.LastObservedAt
	for _, p := range state.Pending {
		if p.Key != "" && !p.Start.IsZero() {
			fresh.pending = append(fresh.pending, UnresolvedMatch{key: p.Key, gameID: p.GameID, queueID: p.QueueID, start: p.Start, lastSeen: p.LastSeen, details: p.Details})
		}
	}
	for _, key := range state.SeenKeys {
		if key != "" {
			fresh.seen[key] = true
		}
	}
	for _, id := range state.SeenHistoryIDs {
		if id != "" {
			fresh.seenHistory[id] = true
		}
	}
	for _, result := range state.Session.Results {
		fresh.seen[result.MatchKey] = true
	}
	fresh.UpdateSessionRank()
	// 1.5.10: drop a duplicate of the same game saved by an older version.
	if fresh.RemoveDuplicateResults() > 0 {
		_ = fresh.saveRecoveryState()
	}
	return fresh, true
}
