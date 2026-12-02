package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"time"
)

// The companion owns the session. Render receives the complete result list
// on each heartbeat, so Render restarts do not erase a running session.
type SessionMatchDetails struct {
	Champion        string `json:"champion"`
	Kills           int    `json:"kills"`
	Deaths          int    `json:"deaths"`
	Assists         int    `json:"assists"`
	CS              int    `json:"cs"`
	DurationSeconds int    `json:"durationSeconds"`
	TeamKills       int    `json:"teamKills"`
}
type SessionMatchResult struct {
	MatchKey    string               `json:"matchKey"`
	Outcome     string               `json:"outcome"`
	CompletedAt int64                `json:"completedAt"`
	QueueID     int                  `json:"queueId,omitempty"`
	Details     *SessionMatchDetails `json:"details,omitempty"`
}
type RiftboardSession struct {
	ID        string `json:"id"`
	StartedAt int64  `json:"startedAt"`
	// When this record became the one shown on stream (1.5.5+). Switching back to an
	// account whose record started earlier must still replace the other account's.
	ActiveSince int64                `json:"activeSince,omitempty"`
	Results     []SessionMatchResult `json:"results"`
	Rank        *SessionRank         `json:"rank,omitempty"`
}
type UnresolvedMatch struct {
	key      string
	gameID   string
	queueID  int
	start    time.Time
	lastSeen time.Time
	details  *SessionMatchDetails
}
type SessionTracker struct {
	Session         RiftboardSession
	recoveryScope   string // Local-only broadcaster/backend scope; never published.
	account         string // Local-only hash of the League account (PUUID); "" until known.
	currentMatchKey string
	currentGameID   string
	currentQueueID  int
	// Set when a match is VERIFIED ranked and running, not after its result.
	// Retain for this streaming session even after the match ends or crashes.
	startedRankedQueue string
	rankBaselines      map[string]RankSnapshot
	rankLatest         map[string]RankSnapshot
	completedGameIDs   map[string]string    // local only: match key -> Riot match ID
	completedStarts    map[string]time.Time // local only: match key -> estimated start
	matchStartEstimate time.Time
	lastGameTime       float64
	sawOngoingGame     bool
	seen               map[string]bool
	latestDetails      *SessionMatchDetails
	eogBaselineID      string
	eogBaselineKnown   bool
	lastObservedAt     time.Time
	pending            []UnresolvedMatch
	seenHistory        map[string]bool
}

func randomID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("system random unavailable: " + err.Error())
	}
	return hex.EncodeToString(b)
}
func newSessionTracker(now time.Time) *SessionTracker {
	return &SessionTracker{
		Session:          RiftboardSession{ID: randomID(), StartedAt: now.UnixMilli(), Results: []SessionMatchResult{}},
		seen:             make(map[string]bool),
		seenHistory:      make(map[string]bool),
		rankBaselines:    make(map[string]RankSnapshot),
		rankLatest:       make(map[string]RankSnapshot),
		completedGameIDs: make(map[string]string),
		completedStarts:  make(map[string]time.Time),
	}
}

// Use only the actual local active player's stats. First match the full
// Riot ID; use a display name only if that name uniquely matches one player.
// Streamer mode may obscure identity: never guess a player in that case.
func sessionPlayerDetails(raw map[string]any, elapsed float64) *SessionMatchDetails {
	active := object(raw["activePlayer"])
	players := list(raw["allPlayers"])
	var selected map[string]any
	full := strings.TrimSpace(st(active["riotId"]))
	if full != "" {
		for _, row := range players {
			p := object(row)
			if strings.EqualFold(strings.TrimSpace(st(p["riotId"])), full) {
				selected = p
				break
			}
		}
	}
	if selected == nil {
		for _, candidate := range []string{st(active["riotIdGameName"]), st(active["summonerName"])} {
			candidate = strings.TrimSpace(candidate)
			if candidate == "" {
				continue
			}
			matches := make([]map[string]any, 0, 2)
			for _, row := range players {
				p := object(row)
				if strings.EqualFold(strings.TrimSpace(st(p["riotIdGameName"])), candidate) || strings.EqualFold(strings.TrimSpace(st(p["summonerName"])), candidate) {
					matches = append(matches, p)
				}
			}
			if len(matches) == 1 {
				selected = matches[0]
				break
			}
			if len(matches) > 1 {
				return nil
			} // ambiguous identity
		}
	}
	if selected == nil {
		return nil
	}
	scores := object(selected["scores"])
	team := st(selected["team"])
	teamKills := 0
	for _, row := range players {
		p := object(row)
		if st(p["team"]) == team {
			teamKills += nn(object(p["scores"])["kills"])
		}
	}
	champion := first(strings.TrimSpace(st(selected["championName"])), strings.TrimPrefix(st(selected["rawChampionName"]), "game_character_displayname_"))
	if champion == "" {
		return nil
	}
	return &SessionMatchDetails{
		Champion: champion, Kills: nn(scores["kills"]), Deaths: nn(scores["deaths"]),
		Assists: nn(scores["assists"]), CS: nn(scores["creepScore"]),
		DurationSeconds: int(math.Max(0, math.Round(elapsed))), TeamKills: teamKills,
	}
}

func (t *SessionTracker) Observe(raw map[string]any, now time.Time) {
	game := object(raw["gameData"])
	elapsed := numb(game["gameTime"])
	// A match start estimate is stable across reconnects, even when Riot's
	// local API momentarily disappears. Never infer a win from disappearance.
	estimated := now.Add(-time.Duration(elapsed * float64(time.Second)))
	if t.currentMatchKey == "" || float64(elapsed)+45 < t.lastGameTime || (!t.seen[t.currentMatchKey] && math.Abs(estimated.Sub(t.matchStartEstimate).Seconds()) > 180) {
		if t.currentMatchKey != "" && t.sawOngoingGame && !t.seen[t.currentMatchKey] {
			t.pending = append(t.pending, UnresolvedMatch{key: t.currentMatchKey, gameID: t.currentGameID, queueID: t.currentQueueID, start: t.matchStartEstimate, lastSeen: t.lastObservedAt, details: t.latestDetails})
			if len(t.pending) > 12 {
				t.pending = t.pending[len(t.pending)-12:]
			}
		}
		preLiveQueue := 0
		if t.currentMatchKey == "" { // LCU may detect the ranked game before port 2999 opens.
			preLiveQueue = t.currentQueueID
		}
		t.currentMatchKey = randomID()
		t.currentGameID = ""
		t.currentQueueID = preLiveQueue
		t.matchStartEstimate = estimated
		t.sawOngoingGame = false
		t.latestDetails = nil
		t.eogBaselineID = ""
		t.eogBaselineKnown = false
	}
	if q := nn(game["queueId"]); q > 0 {
		t.currentQueueID = q
	}
	if id := questGameID(raw); id != "" && t.currentGameID == "" {
		t.currentGameID = id
	}
	t.lastGameTime = float64(elapsed)
	t.lastObservedAt = now
	// If the companion is first launched after the victory/defeat screen,
	// do not count that completed match as part of the *new* session.
	hasEnd := false
	for _, entry := range list(object(raw["events"])["Events"]) {
		if st(object(entry)["EventName"]) == "GameEnd" {
			hasEnd = true
			break
		}
	}
	if !hasEnd {
		t.sawOngoingGame = true
	}
	// A live match with a verified ranked queue activates the rank footer,
	// even when GameEnd has not fired and today's results are still empty.
	// Never activate from a stale GameEnd snapshot first seen at startup.
	if t.sawOngoingGame && rankedQueueType(t.currentQueueID) != "" {
		t.MarkRankedStarted(t.currentQueueID)
	}
	if details := sessionPlayerDetails(raw, elapsed); details != nil {
		// Use latest available stats during the game, even if the final
		// GameEnd response omits activePlayer or the full playerlist.
		t.latestDetails = details
	}
	for _, entry := range list(object(raw["events"])["Events"]) {
		e := object(entry)
		if st(e["EventName"]) != "GameEnd" {
			continue
		}
		result := strings.ToLower(strings.TrimSpace(st(e["Result"])))
		if result != "win" && result != "lose" {
			continue
		}
		if t.seen[t.currentMatchKey] || !t.sawOngoingGame {
			return
		}
		outcome := "L"
		if result == "win" {
			outcome = "W"
		}
		if len(t.Session.Results) < 200 {
			t.Session.Results = append(t.Session.Results, SessionMatchResult{MatchKey: t.currentMatchKey, Outcome: outcome, CompletedAt: now.UnixMilli(), Details: t.latestDetails, QueueID: t.currentQueueID})
		}
		t.seen[t.currentMatchKey] = true
		t.rememberCompletedMatch(t.currentMatchKey, t.currentGameID, t.matchStartEstimate)
		t.UpdateSessionRank()
		return
	}
}

// Observe a post-game LCU result as a fallback when the game client closed
// before the final GameEnd event could be polled (common with surrender).
// A previously-seen EOG gameId is a baseline: it must change after the
// companion observed an ongoing game. No guesses on API disappearance.
func (t *SessionTracker) ObservePostGame(stats map[string]any, liveGame bool, now time.Time) bool {
	id, result, duration := lcuOutcome(stats)
	if liveGame {
		if result != "" && t.currentGameID != "" && id == t.currentGameID && t.sawOngoingGame && !t.seen[t.currentMatchKey] {
			return t.finishVerifiedResult(result, now)
		}
		if t.currentMatchKey != "" && t.sawOngoingGame && !t.eogBaselineKnown && (id != "" || stats["riftboardNoEOG"] == true) {
			t.eogBaselineID = id
			t.eogBaselineKnown = true
		}
		return false
	}
	if id == "" || result == "" || !t.sawOngoingGame || t.currentMatchKey == "" || t.seen[t.currentMatchKey] {
		return false
	}
	if t.currentGameID != "" {
		if id != t.currentGameID {
			return false
		}
		return t.finishVerifiedResult(result, now)
	}
	if !t.eogBaselineKnown || id == t.eogBaselineID {
		return false
	}
	// An end screen from an unrelated / previous game should not count.
	// LCU gameLength is generally seconds but older client builds can
	// occasionally report milliseconds; normalize before comparing.
	if duration > 100000 {
		duration /= 1000
	}
	if duration > 0 && t.lastGameTime > 0 && math.Abs(duration-t.lastGameTime) > 180 {
		return false
	}
	return t.finishVerifiedResult(result, now)
}

func (t *SessionTracker) finishVerifiedResult(result string, now time.Time) bool {
	if len(t.Session.Results) >= 200 || t.currentMatchKey == "" || t.seen[t.currentMatchKey] {
		return false
	}
	if t.currentGameID != "" && t.gameIDAlreadyCounted(t.currentGameID, t.currentMatchKey) {
		t.seen[t.currentMatchKey] = true // the same Riot game was already counted
		return false
	}
	t.Session.Results = append(t.Session.Results, SessionMatchResult{MatchKey: t.currentMatchKey, Outcome: result, CompletedAt: now.UnixMilli(), Details: t.latestDetails, QueueID: t.currentQueueID})
	t.seen[t.currentMatchKey] = true
	t.rememberCompletedMatch(t.currentMatchKey, t.currentGameID, t.matchStartEstimate)
	t.UpdateSessionRank()
	return true
}

// LCU has used both gameQueueConfigId and nested queue.id over its lifetime.
// Accept only positive integral IDs; the ranked decision is restricted to 420/440.
func gameflowQueueID(flow map[string]any) int {
	data := object(flow["gameData"])
	queue := object(data["queue"])
	outer := object(flow["queue"])
	for _, value := range []any{queue["id"], queue["queueId"], queue["gameQueueConfigId"],
		data["queueId"], data["gameQueueConfigId"], outer["id"], outer["queueId"],
		flow["queueId"], flow["gameQueueConfigId"]} {
		var q int
		switch v := value.(type) {
		case float64: // decoded Riot JSON
			if v >= 1 && v <= 10000 && v == float64(int(v)) {
				q = int(v)
			}
		case int: // useful for local / test data
			q = v
		}
		if q > 0 && q <= 10000 {
			return q
		}
	}
	return 0
}

// Capture the authenticated LCU gameflow's queue and exact game ID. A
// ranked game in GameStart/InProgress/Reconnect activates the rank footer
// immediately, without waiting for GameEnd or even for port 2999 to open.
// Champion select and matchmaking must NOT activate it (dodges are not games).
func (t *SessionTracker) ObserveGameflow(flow map[string]any) {
	phase := st(flow["phase"])
	active := phase == "GameStart" || phase == "InProgress" || phase == "Reconnect"
	late := phase == "PreEndOfGame" || phase == "WaitingForStats" || phase == "EndOfGame"
	if !active && !late {
		return
	}
	q := gameflowQueueID(flow)
	if active && rankedQueueType(q) != "" {
		t.MarkRankedStarted(q)
	}
	// When LCU starts before the game API, remember this game's queue for
	// the first active inventory snapshot. A stale postgame phase isn't enough.
	if t.currentMatchKey == "" {
		if active && q > 0 {
			t.currentQueueID = q
		}
		return
	}
	if !t.sawOngoingGame { // No game observed; don't attribute a stale client phase.
		return
	}
	id := questGameID(flow)
	if id == "" {
		id = questGameID(object(flow["gameData"]))
	}
	if id == "" {
		id = gameIDValue(object(flow["gameData"])["gameId"])
	}
	if id == "" {
		id = gameIDValue(object(flow["gameData"])["id"])
	}
	if id == "" {
		id = gameIDValue(flow["gameId"])
	}
	// LCU can advance to the next match before the Live Client opens. Never
	// attach that match's queue or ID to a result still awaiting metadata.
	if id != "" && t.currentGameID != "" && id != t.currentGameID {
		return
	}
	completed := t.seen[t.currentMatchKey]
	if completed && active && (id == "" || t.currentGameID == "") {
		// An active game after GameEnd is ambiguous without an exact ID.
		// A postgame phase may still supply the current match's late queue.
		return
	}
	if q > 0 {
		t.currentQueueID = q
		t.updateCompletedQueue(t.currentMatchKey, q)
	}
	if completed || t.currentGameID != "" {
		return // Late metadata only; don't rewrite a completed game ID.
	}
	if id != "" {
		t.currentGameID = id
	}
}

// Reconcile only verifiable games from the CURRENT local account's match
// history. Do not infer a loss just because the game executable was closed.
// A League Client restart may make the result available later.
func (t *SessionTracker) ObserveHistory(rows []VerifiedMatch, now time.Time) int {
	candidates := append([]UnresolvedMatch(nil), t.pending...)
	if t.currentMatchKey != "" && t.sawOngoingGame && !t.seen[t.currentMatchKey] {
		candidates = append(candidates, UnresolvedMatch{key: t.currentMatchKey, gameID: t.currentGameID, queueID: t.currentQueueID, start: t.matchStartEstimate, lastSeen: t.lastObservedAt, details: t.latestDetails})
	}
	matched := 0
	for _, pending := range candidates {
		if t.seen[pending.key] || pending.start.IsZero() || now.Sub(pending.lastSeen) < 8*time.Second {
			continue
		}
		// Match creation includes loading and can predate gameTime=0. Disallow
		// unrelated earlier matches and ambiguous multiple candidates.
		choices := []VerifiedMatch{}
		for _, m := range rows {
			if t.seenHistory[m.ID] || m.Outcome == "" || t.historyRowAlreadyCounted(m) {
				continue
			}
			if pending.gameID != "" {
				if m.ID == pending.gameID {
					choices = append(choices, m)
				}
				continue
			}
			if m.CreatedAt.IsZero() {
				continue // Exact ID is required when history omits creation time.
			}
			offset := m.CreatedAt.Sub(pending.start)
			if offset < -7*time.Minute || offset > 2*time.Minute {
				continue
			}
			end := m.CreatedAt.Add(time.Duration(m.Duration * float64(time.Second)))
			if end.Before(t.SessionStart()) || end.After(now.Add(15*time.Second)) {
				continue
			}
			choices = append(choices, m)
		}
		if len(choices) != 1 {
			continue
		}
		m := choices[0]
		if len(t.Session.Results) >= 200 {
			break
		}
		t.Session.Results = append(t.Session.Results, SessionMatchResult{
			MatchKey: pending.key, Outcome: m.Outcome, CompletedAt: now.UnixMilli(), Details: pending.details, QueueID: queueFromMatch(m.QueueID, pending.queueID),
		})
		t.seen[pending.key] = true
		t.rememberCompletedMatch(pending.key, m.ID, pending.start)
		t.seenHistory[m.ID] = true
		matched++
		t.UpdateSessionRank()
	}
	if matched > 0 {
		t.RemoveDuplicateResults()
	}
	if len(t.pending) > 0 {
		remaining := t.pending[:0]
		for _, p := range t.pending {
			if !t.seen[p.key] {
				remaining = append(remaining, p)
			}
		}
		t.pending = remaining
	}
	return matched
}

// Completed games may arrive with a verified W/L but no queue metadata.
// Keep Riot IDs and timestamps only in the companion's private local state.
func (t *SessionTracker) rememberCompletedMatch(key, id string, start time.Time) {
	if t.completedGameIDs == nil {
		t.completedGameIDs = make(map[string]string)
	}
	if t.completedStarts == nil {
		t.completedStarts = make(map[string]time.Time)
	}
	if key == "" {
		return
	}
	if id != "" {
		t.completedGameIDs[key] = id
	}
	if !start.IsZero() {
		t.completedStarts[key] = start
	}
}
func (t *SessionTracker) updateCompletedQueue(key string, queue int) bool {
	if key == "" || queue <= 0 {
		return false
	}
	for i := range t.Session.Results {
		r := &t.Session.Results[i]
		if r.MatchKey == key && r.QueueID == 0 {
			r.QueueID = queue
			t.UpdateSessionRank()
			return true
		}
	}
	return false
}
func (t *SessionTracker) HasUnknownCompletedQueues() bool {
	for _, r := range t.Session.Results {
		if r.QueueID == 0 {
			return true
		}
	}
	return false
}

// A match can be counted by the Live Client's GameEnd event before its
// queueId is available. Recover the queue from the authenticated match
// history without recounting the W/L. Prefer exact IDs; only accept a
// unique time-correlated result with the same outcome otherwise.
func (t *SessionTracker) ReconcileCompletedQueues(rows []VerifiedMatch) int {
	changed := 0
	claimed := make(map[string]bool)
	for _, r := range t.Session.Results {
		if id := t.completedGameIDs[r.MatchKey]; id != "" {
			claimed[id] = true
		}
	}
	for i := range t.Session.Results {
		r := &t.Session.Results[i]
		if r.QueueID > 0 {
			continue
		}
		id := t.completedGameIDs[r.MatchKey]
		matches := []VerifiedMatch{}
		for _, m := range rows {
			if m.QueueID <= 0 || m.ID == "" || m.Outcome != r.Outcome {
				continue
			}
			if id != "" {
				if m.ID == id {
					matches = append(matches, m)
				}
				continue
			}
			if claimed[m.ID] || m.CreatedAt.IsZero() {
				continue
			}
			start, ok := t.completedStarts[r.MatchKey]
			if ok && !start.IsZero() {
				offset := m.CreatedAt.Sub(start)
				if offset < -8*time.Minute || offset > 3*time.Minute {
					continue
				}
			} else {
				if m.Duration <= 0 {
					continue
				}
				end := m.CreatedAt.Add(time.Duration(m.Duration * float64(time.Second)))
				completed := time.UnixMilli(r.CompletedAt)
				if completed.Sub(end) < -4*time.Minute || completed.Sub(end) > 6*time.Minute {
					continue
				}
			}
			matches = append(matches, m)
		}
		if len(matches) != 1 {
			continue
		}
		m := matches[0]
		r.QueueID = m.QueueID
		t.rememberCompletedMatch(r.MatchKey, m.ID, m.CreatedAt)
		claimed[m.ID] = true
		changed++
	}
	if changed > 0 {
		t.UpdateSessionRank()
	}
	return changed
}

func (t *SessionTracker) SessionStart() time.Time { return time.UnixMilli(t.Session.StartedAt) }

func (t *SessionTracker) Summary() string {
	w, l := 0, 0
	for _, result := range t.Session.Results {
		if result.Outcome == "W" {
			w++
		} else {
			l++
		}
	}
	return fmt.Sprintf("%dW-%dL", w, l)
}

// ---- 1.5.10: one result per Riot game ----

// gameIDAlreadyCounted reports whether another recorded result is this Riot game.
func (t *SessionTracker) gameIDAlreadyCounted(id, exceptKey string) bool {
	if id == "" {
		return false
	}
	for _, r := range t.Session.Results {
		if r.MatchKey != exceptKey && t.completedGameIDs[r.MatchKey] == id {
			return true
		}
	}
	return false
}

// historyRowAlreadyCounted: a match-history row is already in today's results when a
// result carries its game ID, or (no ID known) a result's match started within the
// same window that history matching uses. Two real games can't start that close.
func (t *SessionTracker) historyRowAlreadyCounted(m VerifiedMatch) bool {
	if t.gameIDAlreadyCounted(m.ID, "") {
		return true
	}
	if m.CreatedAt.IsZero() {
		return false
	}
	for _, r := range t.Session.Results {
		if t.completedGameIDs[r.MatchKey] != "" {
			continue // has its own ID; compared above
		}
		start, ok := t.completedStarts[r.MatchKey]
		if !ok || start.IsZero() {
			continue
		}
		offset := m.CreatedAt.Sub(start)
		if offset >= -7*time.Minute && offset <= 2*time.Minute {
			return true
		}
	}
	return false
}

// RemoveDuplicateResults drops a result that is a second copy of the same Riot game:
// same game ID, or a stats-less result (the "?" entry) with the same outcome whose
// match started within 4 minutes of another result's. The copy with match stats is
// kept. Returns how many were removed. Safe: two real games can't start 4 min apart.
func (t *SessionTracker) RemoveDuplicateResults() int {
	drop := map[int]bool{}
	results := t.Session.Results
	better := func(a, b int) int { // index to keep
		if results[a].Details == nil && results[b].Details != nil {
			return b
		}
		return a
	}
	for i := range results {
		for j := i + 1; j < len(results); j++ {
			if drop[i] || drop[j] {
				continue
			}
			a, b := results[i], results[j]
			idA, idB := t.completedGameIDs[a.MatchKey], t.completedGameIDs[b.MatchKey]
			same := idA != "" && idA == idB
			if !same && a.Outcome == b.Outcome && (a.Details == nil || b.Details == nil) {
				sa, okA := t.completedStarts[a.MatchKey]
				sb, okB := t.completedStarts[b.MatchKey]
				if okA && okB && !sa.IsZero() && !sb.IsZero() {
					d := sa.Sub(sb)
					if d < 0 {
						d = -d
					}
					same = d <= 4*time.Minute && (idA == "" || idB == "" || idA == idB)
				}
			}
			if !same {
				continue
			}
			keep := better(i, j)
			if keep == i {
				drop[j] = true
			} else {
				drop[i] = true
			}
		}
	}
	if len(drop) == 0 {
		return 0
	}
	kept := results[:0:0]
	for i, r := range results {
		if drop[i] {
			delete(t.completedGameIDs, r.MatchKey)
			delete(t.completedStarts, r.MatchKey)
			continue
		}
		kept = append(kept, r)
	}
	t.Session.Results = kept
	t.UpdateSessionRank()
	return len(drop)
}
