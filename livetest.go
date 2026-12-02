//go:build livetest

// Riftboard Live Test: one Windows .exe that reads the local League game
// (port 2999) and serves the real Twitch overlay with a simulated Twitch player
// at http://127.0.0.1:18790 — no backend, no Twitch, no tokens. Testing only.
// Build: see livetest/README.md (go build -tags livetest).
package main

import (
	"context"
	"crypto/x509"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const liveTestBuild = true

// Version of the overlay bundled into this Live Test build.
const liveTestVersion = "1.5.12"

//go:embed livetest/harness.html livetest/twitch-stub.js livetest/demo.json all:livetest/overlay
var liveTestFiles embed.FS

type liveTestSettings struct {
	Source       string `json:"source"` // "live" or "demo"
	Region       string `json:"region"`
	StreamerMode bool   `json:"streamerMode"`
}

type liveTestState struct {
	mu        sync.Mutex
	settings  liveTestSettings
	snapshot  map[string]any // latest live snapshot (JSON form), nil when no game
	session   json.RawMessage
	updatedAt int64
	status    string
	detail    string
	demo      []byte // demo snapshot JSON
	demoStart time.Time
}

func toJSONMap(v any) map[string]any {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out map[string]any
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

// Exactly what the backend would hand the overlay: {snapshot, updatedAt, session}.
func (s *liveTestState) view() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	var snap map[string]any
	var session any = nil
	updated := s.updatedAt
	if s.settings.Source == "demo" {
		var demo struct {
			Snapshot map[string]any `json:"snapshot"`
		}
		_ = json.Unmarshal(s.demo, &demo)
		snap = demo.Snapshot
		if snap != nil {
			// The demo clock advances so spawn timers, UP states and respawns animate.
			base, _ := snap["gameTime"].(float64)
			// Replays a 15-minute stretch so countdowns, "Up" states and despawns keep cycling.
			snap["gameTime"] = base + math.Mod(now.Sub(s.demoStart).Seconds(), 900)
			snap["capturedAt"] = now.UnixMilli()
			updated = now.UnixMilli()
		}
		results := []map[string]any{}
		for i, outcome := range []string{"W", "W", "L", "W", "L", "W"} {
			results = append(results, map[string]any{"matchKey": fmt.Sprintf("%032d", i+1), "outcome": outcome,
				"completedAt": s.demoStart.Add(-time.Duration(6-i) * 35 * time.Minute).UnixMilli()})
		}
		session = map[string]any{"id": "00000000000000000000000000000001", "startedAt": s.demoStart.Add(-4 * time.Hour).UnixMilli(), "results": results}
	} else {
		if s.snapshot != nil {
			b, _ := json.Marshal(s.snapshot)
			_ = json.Unmarshal(b, &snap) // deep copy
		}
		if len(s.session) > 0 {
			session = s.session
		}
	}
	if snap != nil {
		snap["platform"] = s.settings.Region
		if s.settings.StreamerMode {
			// What League's streamer mode does: every OTHER player's Riot ID becomes their champion name.
			players, _ := snap["players"].([]any)
			for _, p := range players {
				player, _ := p.(map[string]any)
				if player == nil || player["active"] == true {
					continue
				}
				if champ, ok := player["champion"].(string); ok && champ != "" {
					player["name"] = champ
				}
			}
		}
	}
	var updatedAt any
	if snap != nil && updated > 0 {
		updatedAt = updated
	}
	return map[string]any{"snapshot": snap, "updatedAt": updatedAt, "session": session}
}

func runLiveTest() {
	log.SetFlags(log.Ltime)
	fmt.Printf("Riftboard Live Test %s — local overlay tester (no backend, no Twitch)\n\n", liveTestVersion)
	state := &liveTestState{settings: liveTestSettings{Source: "live", Region: defaultRegion},
		status: "waiting", detail: "Waiting for a League of Legends match", demoStart: time.Now()}
	state.demo, _ = liveTestFiles.ReadFile("livetest/demo.json")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	go liveTestPoll(ctx, state)

	listener, err := net.Listen("tcp", "127.0.0.1:18790")
	if err != nil {
		listener, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		fmt.Println("Could not open a local port:", err)
		liveTestPause()
		return
	}
	url := "http://" + listener.Addr().String() + "/"
	server := &http.Server{Handler: liveTestHandler(state), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	fmt.Println("Open this page if your browser does not start automatically:")
	fmt.Println("  " + url)
	fmt.Println("\nStart a League match (Practice Tool works) and hover the player on the page.")
	fmt.Println("Only this computer can open the page. Close this window or press Ctrl+C to quit.")
	openBrowser(url)
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdownCtx)
}

func liveTestPause() {
	fmt.Println("Press Enter to close.")
	_, _ = fmt.Scanln()
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

func liveTestSet(state *liveTestState, status, detail string, snap *Snapshot, session RiftboardSession) {
	sessionJSON, _ := json.Marshal(session)
	state.mu.Lock()
	defer state.mu.Unlock()
	if status != state.status || detail != state.detail {
		if status != "live" || state.status != "live" {
			log.Println(detail)
		}
	}
	state.status, state.detail = status, detail
	state.session = sessionJSON
	if snap != nil {
		state.snapshot = toJSONMap(snap)
		state.updatedAt = time.Now().UnixMilli()
	} else {
		state.snapshot = nil
	}
}

// Same Riot read path as the real companion (main.go worker): certificate,
// all-game data, role-quest item enrichment, quest purchase history, verified
// W/L session tracking and rank. Differences: nothing is published, nothing is
// written to disk (the real companion's saved session is never touched), and
// the local quest-control page is not started.
func liveTestPoll(ctx context.Context, state *liveTestState) {
	// Same per-account records as the companion, kept in memory only.
	accounts, _ := newAccountSessions(time.Now().UTC(), "live-test", false)
	session := accounts.Active()
	recovery := &ResultRecoveryDiagnostic{}
	var roots *x509.CertPool
	for roots == nil {
		var err error
		roots, err = getCertificate(ctx)
		if err != nil {
			liveTestSet(state, "error", "Could not download Riot's local certificate (needs internet once); retrying: "+summarizeError(err), nil, session.Session)
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Second):
			}
		}
	}
	client := riotHTTPClient(roots)
	quests := newQuestPurchaseTracker()
	junglePets := newJunglePetTracker()
	champions := newChampionLock()
	live := false
	var lastGameflow, lastHistory, lastRank time.Time
	pollGameflow := func() {
		if time.Since(lastGameflow) < 6*time.Second {
			return
		}
		lastGameflow = time.Now()
		fctx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
		defer cancel()
		if flow, e := readLCUGameflow(fctx); e == nil {
			session.ObserveGameflow(flow)
		}
	}
	for ctx.Err() == nil {
		started := time.Now()
		if accounts.CheckAccount(ctx, time.Now().UTC(), false) {
			session = accounts.Active()
		}
		readCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		raw, err := readGame(readCtx, client)
		cancel()
		if err == nil {
			qctx, qcancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			enrichRoleQuestItems(qctx, client, raw)
			qcancel()
			quests.Observe(raw, time.Now())
			quests.Decorate(raw)
			if matchHasStarted(raw) {
				session.Observe(raw, time.Now().UTC())
			}
			pollGameflow()
			if !session.eogBaselineKnown {
				pctx, pcancel := context.WithTimeout(ctx, 3500*time.Millisecond)
				if stats, e := readLCUPostGame(pctx); e == nil {
					session.ObservePostGame(stats, true, time.Now().UTC())
				}
				pcancel()
			}
			snap, nerr := normalizeGame(raw, time.Now())
			if nerr == nil && !matchHasStarted(raw) {
				liveTestSet(state, "waiting", "Match loading • the scoreboard appears when the game starts", nil, session.Session)
			} else if nerr == nil {
				champions.Apply(&snap)
				junglePets.Apply(&snap)
				if !live {
					log.Printf("Live game connected • %d players", len(snap.Players))
				}
				live = true
				liveTestSet(state, "live", fmt.Sprintf("Live game connected • %d players • %s", len(snap.Players), formatGameClock(snap.GameTime)), &snap, session.Session)
			} else {
				err = nerr
			}
		}
		if err != nil {
			pollGameflow()
			// A finished match (including a surrender) gets its verified result
			// from the League Client, exactly like the companion.
			pctx, pcancel := context.WithTimeout(ctx, 3500*time.Millisecond)
			if stats, e := readLCUPostGame(pctx); e == nil {
				session.ObservePostGame(stats, false, time.Now().UTC())
			}
			pcancel()
			if time.Since(lastHistory) > 15*time.Second {
				lastHistory = time.Now()
				recovery.CheckHistory(session, ctx)
			}
			live = false
			msg := "Waiting for a League of Legends match (Practice Tool works)"
			if !isNoGameError(err) {
				msg = "Game data unavailable: " + summarizeError(err)
			}
			liveTestSet(state, "waiting", msg, nil, session.Session)
		}
		if time.Since(lastRank) >= 12*time.Second {
			lastRank = time.Now()
			if accounts.CheckAccount(ctx, time.Now().UTC(), true) {
				session = accounts.Active()
			}
			rctx, rcancel := context.WithTimeout(ctx, 3500*time.Millisecond)
			if ranked, _, e := readLCURankedStatsWithSource(rctx); e == nil {
				session.ObserveRankedStats(ranked)
			}
			rcancel()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(started.Add(time.Second))):
		}
	}
}

func formatGameClock(seconds float64) string {
	s := int(seconds)
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}

func liveTestHandler(state *liveTestState) http.Handler {
	overlay, _ := fs.Sub(liveTestFiles, "livetest/overlay")
	files := http.FileServer(http.FS(overlay))
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			files.ServeHTTP(w, r)
			return
		}
		page, _ := liveTestFiles.ReadFile("livetest/harness.html")
		html := strings.ReplaceAll(string(page), "{{VERSION}}", liveTestVersion)
		var options strings.Builder
		for _, region := range leagueRegions {
			fmt.Fprintf(&options, `<option value="%s">%s</option>`, region.Platform, region.Label)
		}
		html = strings.Replace(html, "{{REGIONS}}", options.String(), 1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, html)
	})
	mux.HandleFunc("/overlay.html", func(w http.ResponseWriter, r *http.Request) {
		page, err := fs.ReadFile(overlay, "overlay.html")
		if err != nil {
			http.Error(w, "overlay missing from this build", http.StatusInternalServerError)
			return
		}
		// Swap Twitch's helper for a local stub that supplies auth/context.
		html := strings.Replace(string(page), "https://extension-files.twitch.tv/helper/v1/twitch-ext.min.js", "./__twitch-stub.js", 1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, html)
	})
	mux.HandleFunc("/__twitch-stub.js", func(w http.ResponseWriter, r *http.Request) {
		data, _ := liveTestFiles.ReadFile("livetest/twitch-stub.js")
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("/riftboard-config.js", func(w http.ResponseWriter, r *http.Request) {
		// A placeholder HTTPS origin passes the overlay's production URL checks; the
		// stub rewrites requests for it to this local server.
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = io.WriteString(w, `window.RIFTBOARD_CONFIG = { ebsUrl: "https://riftboard.local" };`)
	})
	mux.HandleFunc("/api/scoreboard/", func(w http.ResponseWriter, r *http.Request) {
		body := state.view()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})
	mux.HandleFunc("/api/objective-rules", func(w http.ResponseWriter, r *http.Request) {
		// Test an objective-rules.json override by placing it next to this .exe.
		exe, _ := os.Executable()
		data, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "objective-rules.json"))
		if err != nil || len(data) > 16384 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("/__state", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if r.Header.Get("Content-Type") != "application/json" {
				http.Error(w, "JSON required", http.StatusUnsupportedMediaType)
				return
			}
			var next liveTestSettings
			if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&next); err != nil {
				http.Error(w, "bad settings", http.StatusBadRequest)
				return
			}
			if err := applyLiveTestSettings(state, next); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		state.mu.Lock()
		out := map[string]any{"status": state.status, "detail": state.detail, "settings": state.settings, "version": liveTestVersion}
		state.mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	// Only accept requests addressed to this machine (blocks DNS-rebinding pages).
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(r.Host); err == nil {
			host = h
		}
		if host != "127.0.0.1" && host != "localhost" {
			http.Error(w, "local test server", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func applyLiveTestSettings(state *liveTestState, next liveTestSettings) error {
	if next.Source != "live" && next.Source != "demo" {
		return errors.New("source must be live or demo")
	}
	region := normalizeRegion(next.Region)
	if region == "" {
		return errors.New("unknown region")
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if next.Source == "demo" && state.settings.Source != "demo" {
		state.demoStart = time.Now()
	}
	next.Region = region
	state.settings = next
	return nil
}
