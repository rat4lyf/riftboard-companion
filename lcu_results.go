package main

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The game client (port 2999) may disappear before a surrender's GameEnd
// event is polled. The local League Client sometimes retains the verified
// end-of-game result afterwards. This API is unofficial and optional.
// Never read or send the LCU password beyond these loopback-only requests.
func leagueLockfileCandidates() []string {
	candidates := []string{}
	if p := strings.TrimSpace(os.Getenv("RIFTBOARD_LEAGUE_LOCKFILE")); p != "" {
		candidates = append(candidates, p)
	}
	for _, root := range []string{os.Getenv("SystemDrive") + `\Riot Games\League of Legends`,
		`C:\Riot Games\League of Legends`, `C:\Program Files\Riot Games\League of Legends`,
		`C:\Program Files (x86)\Riot Games\League of Legends`} {
		candidates = append(candidates, filepath.Join(root, "lockfile"))
	}
	return candidates
}
func readLeagueLCUDetails() (port int, password string, ok bool) {
	for _, file := range leagueLockfileCandidates() {
		b, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		parts := strings.Split(strings.TrimSpace(string(b)), ":")
		// LeagueClient:pid:port:password:https
		if len(parts) != 5 || parts[0] != "LeagueClient" || parts[4] != "https" {
			continue
		}
		p, err := strconv.Atoi(parts[2])
		if err != nil || p < 1024 || p > 65535 || len(parts[3]) < 5 {
			continue
		}
		return p, parts[3], true
	}
	// Last resort: derive a custom install root from the LeagueClient.exe
	// executable path. Do not inspect process command-line auth tokens.
	if file := discoverLeagueLockfile(); file != "" {
		if b, err := os.ReadFile(file); err == nil {
			parts := strings.Split(strings.TrimSpace(string(b)), ":")
			if len(parts) == 5 && parts[0] == "LeagueClient" && parts[4] == "https" {
				if p, err := strconv.Atoi(parts[2]); err == nil && p >= 1024 && p <= 65535 && len(parts[3]) >= 5 {
					return p, parts[3], true
				}
			}
		}
	}
	return 0, "", false
}

var sharedLCUClient = newLCUClient()

func localLCUClient() *http.Client { return sharedLCUClient }

func newLCUClient() *http.Client {
	return &http.Client{Timeout: 3500 * time.Millisecond, CheckRedirect: rejectRedirect, Transport: &http.Transport{Proxy: nil,
		DialContext:     (&net.Dialer{Timeout: 500 * time.Millisecond}).DialContext,
		IdleConnTimeout: 30 * time.Second, MaxIdleConns: 4, MaxIdleConnsPerHost: 2, MaxConnsPerHost: 4,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}}}
}
func setLCUAuth(req *http.Request, password string) {
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("riot:"+password)))
}
func readLCUPostGame(ctx context.Context) (map[string]any, error) {
	port, password, ok := readLeagueLCUDetails()
	if !ok {
		return nil, fmt.Errorf("League Client lockfile unavailable")
	}
	// TLS exception is isolated to a loopback-only client, never global.
	client := localLCUClient()
	url := fmt.Sprintf("https://127.0.0.1:%d/lol-end-of-game/v1/eog-stats-block", port)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	setLCUAuth(req, password)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return map[string]any{"riftboardNoEOG": true}, nil
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("LCU result unavailable: HTTP %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}
func lcuOutcome(stats map[string]any) (string, string, float64) {
	id := strings.TrimSpace(st(stats["gameId"]))
	if id == "" {
		if n, ok := stats["gameId"].(float64); ok && n > 0 {
			id = strconv.FormatInt(int64(n), 10)
		}
	}
	if id == "" || id == "0" {
		return "", "", 0
	}
	duration := numb(stats["gameLength"])
	if duration < 0 || math.IsNaN(duration) {
		duration = 0
	}
	local := object(stats["localPlayer"])
	winValue, hasWin := object(local["stats"])["WIN"]
	if hasWin {
		switch v := winValue.(type) {
		case bool:
			if v {
				return id, "W", duration
			}
			return id, "L", duration
		case float64:
			if v == 1 {
				return id, "W", duration
			}
			if v == 0 {
				return id, "L", duration
			}
		case string:
			if strings.EqualFold(v, "win") || v == "1" || strings.EqualFold(v, "true") {
				return id, "W", duration
			}
			if strings.EqualFold(v, "lose") || v == "0" || strings.EqualFold(v, "false") {
				return id, "L", duration
			}
		}
	}
	for _, entry := range list(stats["teams"]) {
		t := object(entry)
		if t["isPlayerTeam"] == true {
			if w, ok := t["isWinningTeam"].(bool); ok {
				if w {
					return id, "W", duration
				}
				return id, "L", duration
			}
		}
	}
	return id, "", duration
}

// Local-only authenticated LCU endpoints: never send these identities or
// lockfile credentials to Render or include them in public diagnostics.
func readLCUResource(ctx context.Context, route string) (map[string]any, error) {
	port, password, ok := readLeagueLCUDetails()
	if !ok {
		return nil, fmt.Errorf("League Client lockfile unavailable")
	}
	client := localLCUClient()
	req, e := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("https://127.0.0.1:%d%s", port, route), nil)
	if e != nil {
		return nil, e
	}
	setLCUAuth(req, password)
	res, e := client.Do(req)
	if e != nil {
		return nil, e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("League Client resource unavailable: HTTP %d", res.StatusCode)
	}
	var data map[string]any
	if e := json.NewDecoder(io.LimitReader(res.Body, 1024*1024)).Decode(&data); e != nil {
		return nil, e
	}
	return data, nil
}
func readLCUCurrentSummoner(ctx context.Context) (map[string]any, error) {
	return readLCUResource(ctx, "/lol-summoner/v1/current-summoner")
}
func readLCUGameflow(ctx context.Context) (map[string]any, error) {
	return readLCUResource(ctx, "/lol-gameflow/v1/session")
}
