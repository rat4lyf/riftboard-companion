package main

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// The League Client supplies rank for the logged-in streamer account. The
// undocumented LCU endpoint may be unavailable; never guess LP from wins.
type RankSnapshot struct {
	QueueType    string `json:"queueType"`
	Tier         string `json:"tier"`
	Division     string `json:"division"`
	LeaguePoints int    `json:"leaguePoints"`
}

type SessionRank struct {
	QueueType    string `json:"queueType"`
	Tier         string `json:"tier"`
	Division     string `json:"division"`
	LeaguePoints int    `json:"leaguePoints"`
	LPChange     *int   `json:"lpChange,omitempty"`
	RankedGames  int    `json:"rankedGames"`
}

const soloQueue = "RANKED_SOLO_5x5"
const flexQueue = "RANKED_FLEX_SR"

func rankedQueueType(queueID int) string {
	switch queueID {
	case 420:
		return soloQueue
	case 440:
		return flexQueue
	default:
		return ""
	}
}

// Some client builds return an incomplete current-ranked-stats document.
// Fall back to the SAME authenticated local account's /ranked-stats/{puuid};
// never query arbitrary players or transmit account identifiers to Render.
func readLCURankedStatsWithSource(ctx context.Context) (map[string]any, string, error) {
	payload, primaryErr := readLCUResource(ctx, "/lol-ranked/v1/current-ranked-stats")
	if primaryErr == nil && len(parseRankSnapshots(payload)) > 0 {
		return payload, "current-ranked-stats", nil
	}
	current, currentErr := readLCUCurrentSummoner(ctx)
	if currentErr == nil {
		puuid := strings.TrimSpace(st(current["puuid"]))
		if puuid != "" {
			fallback, fallbackErr := readLCUResource(ctx, "/lol-ranked/v1/ranked-stats/"+url.PathEscape(puuid))
			if fallbackErr == nil && len(parseRankSnapshots(fallback)) > 0 {
				return fallback, "authenticated-ranked-stats", nil
			}
		}
	}
	if primaryErr != nil {
		return nil, "unavailable", primaryErr
	}
	// Return a successful but unranked document rather than manufacturing a
	// ranked result. Diagnostic will distinguish this from a network error.
	return payload, "no_valid_rank_in_response", nil
}
func readLCURankedStats(ctx context.Context) (map[string]any, error) {
	payload, _, err := readLCURankedStatsWithSource(ctx)
	return payload, err
}

// Read the same queueMap field the League Client rank page uses. The queue
// array is a fallback for client builds that don't populate queueMap.
func parseRankSnapshots(payload map[string]any) map[string]RankSnapshot {
	out := make(map[string]RankSnapshot)
	queueMap := object(payload["queueMap"])
	for _, q := range []string{soloQueue, flexQueue} {
		raw := object(queueMap[q])
		if len(raw) == 0 {
			for _, row := range list(payload["queues"]) {
				v := object(row)
				if strings.EqualFold(st(v["queueType"]), q) {
					raw = v
					break
				}
			}
		}
		if len(raw) == 0 {
			continue
		}
		tier := strings.ToUpper(strings.TrimSpace(first(st(raw["tier"]), st(raw["rankedTier"]))))
		division := strings.ToUpper(strings.TrimSpace(first(st(raw["division"]), st(raw["rankedDivision"]))))
		if tier == "" || tier == "NONE" || tier == "UNRANKED" || tier == "NA" {
			continue
		}
		lp := nn(raw["leaguePoints"])
		if raw["leaguePoints"] == nil {
			lp = nn(raw["rankedLP"])
		}
		if lp < 0 || lp > 5000 {
			continue
		}
		out[q] = RankSnapshot{QueueType: q, Tier: tier, Division: division, LeaguePoints: lp}
	}
	return out
}

// A promotion across Diamond I -> Master, or between numbered tiers, must
// retain the LP gained rather than simply subtracting displayed LP values.
// Apex ranks share the same LP ladder (Master/GM/Challenger).
func rankTotalLP(r RankSnapshot) (int, bool) {
	tiers := map[string]int{"IRON": 0, "BRONZE": 1, "SILVER": 2, "GOLD": 3, "PLATINUM": 4, "EMERALD": 5, "DIAMOND": 6}
	if n, ok := tiers[r.Tier]; ok {
		divisions := map[string]int{"IV": 0, "III": 1, "II": 2, "I": 3}
		d, yes := divisions[r.Division]
		if !yes {
			return 0, false
		}
		return (n*4+d)*100 + r.LeaguePoints, true
	}
	for _, t := range []string{"MASTER", "GRANDMASTER", "CHALLENGER"} {
		if r.Tier == t {
			return 7*400 + r.LeaguePoints, true
		}
	}
	return 0, false
}

func validRank(r RankSnapshot) bool { _, ok := rankTotalLP(r); return ok }

// Capture a baseline before the first confirmed ranked result. A baseline
// first obtained only after that result would yield a bogus 0 LP gain.
func (t *SessionTracker) ObserveRankedStats(payload map[string]any) {
	snapshots := parseRankSnapshots(payload)
	if t.rankBaselines == nil {
		t.rankBaselines = make(map[string]RankSnapshot)
	}
	if t.rankLatest == nil {
		t.rankLatest = make(map[string]RankSnapshot)
	}
	for q, r := range snapshots {
		if !validRank(r) {
			continue
		}
		if _, exists := t.rankBaselines[q]; !exists && !t.hasCompletedRankedQueue(q) && !t.HasUnknownCompletedQueues() {
			t.rankBaselines[q] = r
		}
		t.rankLatest[q] = r
	}
	t.UpdateSessionRank()
}

func (t *SessionTracker) hasCompletedRankedQueue(q string) bool {
	for _, m := range t.Session.Results {
		if rankedQueueType(m.QueueID) == q {
			return true
		}
	}
	return false
}

// A confirmed live ranked game is sufficient to turn on the rank footer.
// An account's existing rank alone is NOT sufficient (unranked-only sessions
// continue to show the Riftboard start time). This remains active after exit.
func (t *SessionTracker) MarkRankedStarted(queueID int) {
	q := rankedQueueType(queueID)
	if q == "" {
		return
	}
	if t.startedRankedQueue != q {
		t.startedRankedQueue = q
		t.UpdateSessionRank()
	}
}

// Called after a ranked match starts, a verified result, and each rank poll.
func (t *SessionTracker) UpdateSessionRank() {
	q := t.startedRankedQueue
	count := 0
	if q == "" { // Backward compatibility with saved sessions before v1.4.19.
		for _, m := range t.Session.Results {
			if kind := rankedQueueType(m.QueueID); kind != "" {
				q = kind
			}
		}
	}
	if q == "" {
		t.Session.Rank = nil
		return
	}
	for _, m := range t.Session.Results {
		if rankedQueueType(m.QueueID) == q {
			count++
		}
	}
	current, ok := t.rankLatest[q]
	if !ok || !validRank(current) {
		t.Session.Rank = nil
		return
	}
	entry := &SessionRank{QueueType: q, Tier: current.Tier, Division: current.Division, LeaguePoints: current.LeaguePoints, RankedGames: count}
	if baseline, exists := t.rankBaselines[q]; exists {
		a, okA := rankTotalLP(baseline)
		b, okB := rankTotalLP(current)
		if okA && okB {
			diff := b - a
			entry.LPChange = &diff
		}
	}
	t.Session.Rank = entry
}

func validateRankSnapshots(s map[string]RankSnapshot) error {
	for queue, r := range s {
		if rankedQueueType(420) != queue && rankedQueueType(440) != queue {
			return fmt.Errorf("unknown queue")
		}
		if !validRank(r) {
			return fmt.Errorf("invalid rank")
		}
	}
	return nil
}
