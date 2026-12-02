package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Exposed diagnostic intentionally contains no summoner names, game IDs,
// passwords, Riot IDs or raw API responses.
type ResultRecoveryDiagnostic struct {
	Version              string `json:"version"`
	GeneratedAt          string `json:"generatedAt"`
	SessionRestored      bool   `json:"sessionRestored"`
	SessionResults       int    `json:"sessionResults"`
	UnresolvedMatches    int    `json:"unresolvedMatches"`
	UnresolvedAgeSeconds int    `json:"oldestUnresolvedAgeSeconds"`
	ExactGameIDAvailable bool   `json:"exactGameIdAvailable"`
	LiveGameObserved     bool   `json:"liveGameObserved"`
	GameflowChecks       int    `json:"gameflowChecks"`
	GameflowSuccesses    int    `json:"gameflowSuccesses"`
	GameflowLastError    string `json:"gameflowLastError,omitempty"`
	HistoryChecks        int    `json:"historyChecks"`
	HistorySuccesses     int    `json:"historySuccesses"`
	HistoryLastError     string `json:"historyLastError,omitempty"`
	HistoryParsedResults int    `json:"historyParsedResults"`
	CurrentSummonerOK    bool   `json:"currentSummonerAvailable"`
	EndScreenChecks      int    `json:"endScreenChecks"`
	EndScreenSuccesses   int    `json:"endScreenSuccesses"`
	EndScreenLastError   string `json:"endScreenLastError,omitempty"`
	RecoveredResults     int    `json:"recoveredResults"`
	ResultStatus         string `json:"resultStatus"`
	Note                 string `json:"note"`
}

func recoveryErrorKind(err error) string {
	if err == nil {
		return ""
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timeout"
	}
	s := strings.ToLower(err.Error())
	switch {
	case strings.Contains(s, "lockfile"):
		return "lockfile_not_found"
	case strings.Contains(s, "http 404"):
		return "http_404"
	case strings.Contains(s, "http 401") || strings.Contains(s, "http 403"):
		return "authentication_error"
	case strings.Contains(s, "http 500") || strings.Contains(s, "http 503"):
		return "server_unavailable"
	case strings.Contains(s, "connection refused"), strings.Contains(s, "connectex"):
		return "client_not_running"
	case strings.Contains(s, "deadline"), strings.Contains(s, "timeout"):
		return "timeout"
	case strings.Contains(s, "decode"), strings.Contains(s, "unexpected eof"):
		return "invalid_response"
	default:
		return "request_failed"
	}
}
func (d *ResultRecoveryDiagnostic) Write(tr *SessionTracker) {
	if d == nil || tr == nil {
		return
	}
	d.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	d.Version = version
	d.SessionResults = len(tr.Session.Results)
	d.ExactGameIDAvailable = tr.currentGameID != ""
	d.LiveGameObserved = tr.sawOngoingGame
	count := 0
	oldest := time.Duration(0)
	for _, p := range tr.pending {
		if tr.seen[p.key] {
			continue
		}
		count++
		age := time.Since(p.lastSeen)
		if age > oldest {
			oldest = age
		}
	}
	if tr.currentMatchKey != "" && tr.sawOngoingGame && !tr.seen[tr.currentMatchKey] && !tr.lastObservedAt.IsZero() && time.Since(tr.lastObservedAt) > 8*time.Second {
		count++
		if age := time.Since(tr.lastObservedAt); age > oldest {
			oldest = age
		}
	}
	d.UnresolvedMatches = count
	d.UnresolvedAgeSeconds = int(oldest.Seconds())
	switch {
	case count > 0 && d.HistorySuccesses == 0:
		d.ResultStatus = "waiting_for_match_history_api"
	case count > 0:
		d.ResultStatus = "waiting_for_verified_result"
	default:
		d.ResultStatus = "no_unresolved_matches"
	}
	d.Note = "Only Riot-confirmed results are counted. An exit/crash without a published result remains pending. No credentials or player identifiers included."
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return
	}
	dir, err := dataDir()
	if err != nil {
		return
	}
	path := filepath.Join(dir, "match-result-diagnostic.json")
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0600) != nil {
		return
	}
	if os.Rename(tmp, path) != nil {
		_ = os.Remove(path)
		_ = os.Rename(tmp, path)
	}
}

// CheckHistory uses the authenticated League Client endpoint even if port
// 2999 is gone. No result is recorded until we can match it to the local
// account and the observed match identity/time window.
func (d *ResultRecoveryDiagnostic) CheckHistory(tr *SessionTracker, parents ...context.Context) {
	d.HistoryChecks++
	parent := context.Background()
	if len(parents) > 0 {
		parent = parents[0]
	}
	ctx, cancel := context.WithTimeout(parent, 5500*time.Millisecond)
	defer cancel()
	payload, err := readLCUMatchHistory(ctx)
	if err != nil {
		d.HistoryLastError = recoveryErrorKind(err)
		return
	}
	d.HistorySuccesses++
	d.HistoryLastError = ""
	identityCtx, identityCancel := context.WithTimeout(ctx, 3000*time.Millisecond)
	current, err := readLCUCurrentSummoner(identityCtx)
	identityCancel()
	d.CurrentSummonerOK = err == nil && len(current) > 0
	rows := parseVerifiedHistoryForSummoner(payload, current)
	d.HistoryParsedResults = len(rows)
	if n := tr.ReconcileCompletedQueues(rows); n > 0 {
		log.Printf("Reconciled queue metadata for %d completed game(s)", n)
	}
	if n := tr.ObserveHistory(rows, time.Now().UTC()); n > 0 {
		d.RecoveredResults += n
		log.Printf("Recovered %d authenticated and correlated match-history result(s)", n)
	}
}
