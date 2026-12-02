package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// This local-only diagnostic never contains player IDs, game IDs, passwords,
// tokens or raw Riot API responses.
type RankDiagnostic struct {
	Version               string   `json:"version"`
	GeneratedAt           string   `json:"generatedAt"`
	RankChecks            int      `json:"rankChecks"`
	RankResponses         int      `json:"rankResponses"`
	LastSource            string   `json:"lastSource"`
	LastError             string   `json:"lastError,omitempty"`
	LastValidQueues       int      `json:"lastValidQueues"`
	SessionGames          int      `json:"sessionGames"`
	CompletedQueueIDs     []int    `json:"completedQueueIds"`
	UnclassifiedGames     int      `json:"unclassifiedGames"`
	ConfirmedRankedGames  int      `json:"confirmedRankedGames"`
	StartedRankedQueue    string   `json:"startedRankedQueue,omitempty"`
	ActiveQueueID         int      `json:"activeQueueId,omitempty"`
	RankQueueTypes        []string `json:"availableRankQueues"`
	StartingRankAvailable bool     `json:"startingRankAvailable"`
	CurrentRankAvailable  bool     `json:"currentRankAvailable"`
	FooterRankPublished   bool     `json:"rankFooterPublished"`
	Reason                string   `json:"reason"`
	Note                  string   `json:"note"`
}

func (d *RankDiagnostic) RecordRead(source string, err error, ranked map[string]any) {
	d.RankChecks++
	d.LastSource = source
	d.LastError = recoveryErrorKind(err)
	d.LastValidQueues = 0
	if err == nil {
		d.RankResponses++
		d.LastValidQueues = len(parseRankSnapshots(ranked))
	}
}
func (d *RankDiagnostic) Write(t *SessionTracker) {
	if d == nil || t == nil {
		return
	}
	d.Version = version
	d.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	d.SessionGames = len(t.Session.Results)
	d.UnclassifiedGames = 0
	d.ConfirmedRankedGames = 0
	d.CompletedQueueIDs = make([]int, 0, len(t.Session.Results))
	latestQueue := t.startedRankedQueue
	d.StartedRankedQueue = t.startedRankedQueue
	d.ActiveQueueID = t.currentQueueID
	for _, r := range t.Session.Results {
		d.CompletedQueueIDs = append(d.CompletedQueueIDs, r.QueueID)
		if r.QueueID == 0 {
			d.UnclassifiedGames++
		}
		if q := rankedQueueType(r.QueueID); q != "" {
			d.ConfirmedRankedGames++
			if latestQueue == "" {
				latestQueue = q
			}
		}
	}
	d.RankQueueTypes = make([]string, 0, 2)
	for _, q := range []string{soloQueue, flexQueue} {
		if r, ok := t.rankLatest[q]; ok && validRank(r) {
			d.RankQueueTypes = append(d.RankQueueTypes, q)
		}
	}
	_, d.StartingRankAvailable = t.rankBaselines[latestQueue]
	_, d.CurrentRankAvailable = t.rankLatest[latestQueue]
	d.FooterRankPublished = t.Session.Rank != nil
	switch {
	case d.StartedRankedQueue != "" && !d.CurrentRankAvailable && d.RankResponses == 0:
		d.Reason = "ranked_match_started_but_league_client_rank_api_unavailable"
	case d.StartedRankedQueue != "" && !d.CurrentRankAvailable:
		d.Reason = "ranked_match_started_but_rank_not_returned"
	case d.StartedRankedQueue != "" && t.Session.Rank == nil:
		d.Reason = "ranked_match_started_but_rank_not_published"
	case d.StartedRankedQueue != "" && !d.StartingRankAvailable:
		d.Reason = "rank_visible_lp_baseline_unavailable"
	case d.StartedRankedQueue != "":
		d.Reason = "rank_visible_in_companion_verify_render_and_twitch_deployment"
	case d.ConfirmedRankedGames == 0 && d.UnclassifiedGames > 0:
		d.Reason = "completed_games_missing_queue_metadata"
	case d.ConfirmedRankedGames == 0:
		d.Reason = "no_confirmed_ranked_games_this_session"
	case !d.CurrentRankAvailable && d.RankResponses == 0:
		d.Reason = "league_client_rank_api_unavailable"
	case !d.CurrentRankAvailable:
		d.Reason = "ranked_stats_missing_or_unranked"
	case t.Session.Rank == nil:
		d.Reason = "rank_not_published_check_companion_logic"
	case !d.StartingRankAvailable:
		d.Reason = "rank_visible_lp_baseline_unavailable"
	default:
		d.Reason = "rank_visible_in_companion_verify_render_and_twitch_deployment"
	}
	d.Note = "No account identifiers, tokens, match IDs or raw Riot payloads. If footerRankPublished is true but Twitch still shows startup time, update Render and Twitch assets, and verify the active companion version."
	dir, e := dataDir()
	if e != nil {
		return
	}
	b, e := json.MarshalIndent(d, "", "  ")
	if e != nil {
		return
	}
	path := filepath.Join(dir, "rank-diagnostic.json")
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0600) != nil {
		return
	}
	if os.Rename(tmp, path) != nil {
		_ = os.Remove(path)
		_ = os.Rename(tmp, path)
	}
}
