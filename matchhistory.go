package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The League Client API is unsupported and may change. Only an authenticated
// local League client can provide this optional post-game reconciliation.
const lcuMatchHistoryPath = "/lol-match-history/v1/products/lol/current-summoner/matches?begIndex=0&endIndex=12"

type VerifiedMatch struct {
	ID        string
	CreatedAt time.Time
	Duration  float64
	Outcome   string
	QueueID   int
}

func parseVerifiedHistory(history map[string]any) []VerifiedMatch {
	return parseVerifiedHistoryForSummoner(history, nil)
}
func gameIDValue(v any) string {
	switch n := v.(type) {
	case string:
		return strings.TrimSpace(n)
	case float64:
		if n > 0 && math.IsNaN(n) == false {
			return strconv.FormatInt(int64(n), 10)
		}
	}
	return ""
}
func sameLCUSummoner(p map[string]any, current map[string]any) bool {
	if len(current) == 0 {
		return false
	}
	for _, pair := range [][2]string{{"puuid", "puuid"}, {"summonerId", "summonerId"}, {"summonerId", "id"}, {"accountId", "accountId"}, {"currentAccountId", "accountId"}, {"summonerName", "displayName"}} {
		a, b := strings.TrimSpace(gameIDValue(p[pair[0]])), strings.TrimSpace(gameIDValue(current[pair[1]]))
		if a != "" && b != "" && strings.EqualFold(a, b) {
			return true
		}
	}
	return false
}
func parseVerifiedHistoryForSummoner(history map[string]any, current map[string]any) []VerifiedMatch {
	out := []VerifiedMatch{}
	rows := list(object(history["games"])["games"])
	if len(rows) == 0 {
		rows = list(history["games"])
	}
	for _, row := range rows {
		g := object(row)
		id := st(g["gameId"])
		if id == "" {
			if n, ok := g["gameId"].(float64); ok && n > 0 && !math.IsInf(n, 0) && !math.IsNaN(n) {
				id = strconv.FormatInt(int64(n), 10)
			}
		}
		if id == "" || id == "0" {
			continue
		}
		creation, _ := g["gameCreation"].(float64)
		var when time.Time
		if creation > 1e11 {
			when = time.UnixMilli(int64(creation))
		} else if creation > 1e9 {
			when = time.Unix(int64(creation), 0)
		}
		if when.IsZero() {
			if parsed, err := time.Parse(time.RFC3339, st(g["gameCreationDate"])); err == nil {
				when = parsed
			}
		}
		// Missing creation time is still useful for an exact game-ID match.
		// ObserveHistory requires a valid time when no exact ID was recorded.
		identities := list(g["participantIdentities"])
		participants := list(g["participants"])
		pid := -1
		matches := 0
		for _, entry := range identities {
			row := object(entry)
			if len(identities) == 1 || sameLCUSummoner(object(row["player"]), current) {
				pid = nn(row["participantId"])
				matches++
			}
		}
		// Some LCU current-summoner MATCH SUMMARY responses return only
		// the current account's participant (not a 10-person identity map).
		// This is safe because readLCUMatchHistory is authenticated against
		// /current-summoner/matches. Full ten-player matches require identity.
		if matches == 0 && len(participants) == 1 {
			pid = nn(object(participants[0])["participantId"])
			matches = 1
		}
		if matches == 0 && len(participants) > 1 {
			for _, entry := range participants {
				p := object(entry)
				if sameLCUSummoner(p, current) || sameLCUSummoner(object(p["player"]), current) {
					pid = nn(p["participantId"])
					matches++
				}
			}
		}
		// Some single-player current-summoner summaries use participantId=0.
		// Never accept a zero ID when there are multiple participants.
		if matches != 1 || pid < 0 || pid > 10 || (pid == 0 && len(participants) != 1) {
			continue
		}
		outcome := ""
		for _, candidate := range participants {
			p := object(candidate)
			if nn(p["participantId"]) != pid {
				continue
			}
			win := object(p["stats"])["win"]
			if win == nil {
				win = p["win"]
			}
			switch v := win.(type) {
			case bool:
				if v {
					outcome = "W"
				} else {
					outcome = "L"
				}
			case string:
				s := strings.ToLower(strings.TrimSpace(v))
				if s == "win" || s == "victory" {
					outcome = "W"
				} else if s == "fail" || s == "loss" || s == "lose" || s == "defeat" {
					outcome = "L"
				}
			case float64:
				if v == 1 {
					outcome = "W"
				} else if v == 0 {
					outcome = "L"
				}
			}
			break
		}
		if outcome == "" {
			continue
		}
		dur := numb(g["gameDuration"])
		if math.IsNaN(dur) || dur < 0 {
			continue
		}
		if dur > 100000 {
			dur /= 1000
		}
		out = append(out, VerifiedMatch{ID: id, CreatedAt: when, Duration: dur, Outcome: outcome, QueueID: nn(g["queueId"])})
	}
	return out
}

func readLCUMatchHistory(ctx context.Context) (map[string]any, error) {
	port, password, ok := readLeagueLCUDetails()
	if !ok {
		return nil, fmt.Errorf("League Client lockfile unavailable")
	}
	client := localLCUClient()
	url := fmt.Sprintf("https://127.0.0.1:%d%s", port, lcuMatchHistoryPath)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	setLCUAuth(req, password)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("match history unavailable: HTTP %d", resp.StatusCode)
	}
	var result map[string]any
	if err = json.NewDecoder(io.LimitReader(resp.Body, 8*1024*1024)).Decode(&result); err != nil {
		return nil, err
	}
	return result, nil
}

// Favor confirmed history queue metadata over live gameflow metadata.
func queueFromMatch(historyQueue, observedQueue int) int {
	if historyQueue > 0 {
		return historyQueue
	}
	return observedQueue
}
