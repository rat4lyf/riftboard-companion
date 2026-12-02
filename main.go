package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"
)

const riotAPI = "https://127.0.0.1:2999/liveclientdata/allgamedata"
const certURL = "https://static.developer.riotgames.com/docs/lol/riotgames.pem"
const version = "1.5.10"

// Config is intentionally compatible with the existing Riftboard EBS server.
type Config struct {
	ChannelID string `json:"channelId"`
	Token     string `json:"token"`
	EBSURL    string `json:"ebsUrl"`
	PollMS    int    `json:"pollMs"`
	// League server picked in Setup (platform ID such as NA1 or EUW1).
	Region string `json:"region,omitempty"`
}
type Status struct {
	State     string    `json:"state"`
	Message   string    `json:"message"`
	Players   int       `json:"players"`
	UpdatedAt time.Time `json:"updatedAt"`
	Version   string    `json:"version"`
	PID       int       `json:"pid"`
}

func dataDir() (string, error) {
	// The Windows UI uses LOCALAPPDATA; do not use os.UserConfigDir,
	// which resolves to roaming APPDATA on Windows.
	dir := os.Getenv("LOCALAPPDATA")
	if dir == "" {
		var err error
		dir, err = os.UserConfigDir()
		if err != nil {
			return "", err
		}
	}
	p := filepath.Join(dir, "Riftboard")
	return p, os.MkdirAll(p, 0700)
}
func configPath() string { p, _ := dataDir(); return filepath.Join(p, "settings.json") }
func statusPath() string { p, _ := dataDir(); return filepath.Join(p, "status.json") }
func stopPath() string   { p, _ := dataDir(); return filepath.Join(p, "stop.request") }
func readConfig() (Config, error) {
	c, err := loadSettings()
	if err != nil {
		return c, err
	}
	return validateConfig(c)
}

// Shared by the native setup UI and the background worker.
func validateConfig(c Config) (Config, error) {
	c.ChannelID = strings.TrimSpace(c.ChannelID)
	c.EBSURL = strings.TrimRight(strings.TrimSpace(c.EBSURL), "/")
	if !regexp.MustCompile(`^[0-9]{1,20}$`).MatchString(c.ChannelID) {
		return c, errors.New("Twitch broadcaster ID must be numeric")
	}
	if len(c.Token) < 16 || len(c.Token) > 256 || strings.IndexFunc(c.Token, func(r rune) bool { return unicode.IsSpace(r) || r == '\ufeff' || r == ':' }) >= 0 {
		return c, errors.New("companion token must contain 16–256 characters without whitespace or colons")
	}
	u, err := url.Parse(c.EBSURL)
	if err != nil {
		return c, err
	}
	if u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return c, errors.New("backend URL must be a plain HTTPS origin, for example https://YOUR-SUBDOMAIN.falix.org")
	}
	if strings.TrimSpace(c.Region) == "" {
		c.Region = defaultRegion
	}
	if c.Region = normalizeRegion(c.Region); c.Region == "" {
		return c, errors.New("choose your League server region")
	}
	// 1.5.6: read League and publish every second (the backend accepts one update per
	// second). 2000 was the fixed value saved by older versions' Setup, not a choice.
	if c.PollMS == 0 || c.PollMS == 2000 {
		c.PollMS = 1000
	}
	if c.PollMS < 1000 {
		c.PollMS = 1000
	}
	if c.PollMS > 10000 {
		c.PollMS = 10000
	}
	return c, nil
}
func writeStatus(state, msg string, n int) {
	s := Status{State: state, Message: msg, Players: n, UpdatedAt: time.Now().UTC(), Version: version, PID: os.Getpid()}
	b, _ := json.MarshalIndent(s, "", "  ")
	path := statusPath()
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0600) == nil {
		if err := os.Rename(tmp, path); err != nil {
			_ = os.Remove(path)
			_ = os.Rename(tmp, path)
		}
	}
}
func enableLogging() {
	dir, err := dataDir()
	if err != nil {
		return
	}
	path := filepath.Join(dir, "companion.log")
	if st, err := os.Stat(path); err == nil && st.Size() > 2*1024*1024 {
		_ = os.Rename(path, filepath.Join(dir, "companion.old.log"))
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err == nil {
		log.SetOutput(f)
	}
	log.SetFlags(log.LstdFlags | log.LUTC)
}
func getCertificate(ctx context.Context) (*x509.CertPool, error) {
	dir, err := dataDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "riotgames.pem")
	b, err := os.ReadFile(path)
	roots := x509.NewCertPool()
	if err == nil && len(b) <= 128*1024 && roots.AppendCertsFromPEM(b) {
		return roots, nil
	}
	{
		ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "GET", certURL, nil)
		resp, err := (&http.Client{Timeout: 12 * time.Second, CheckRedirect: rejectRedirect}).Do(req)
		if err != nil {
			return nil, fmt.Errorf("could not download Riot certificate: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("Riot certificate download returned HTTP %d", resp.StatusCode)
		}
		b, err = io.ReadAll(io.LimitReader(resp.Body, 128*1024+1))
		if err != nil {
			return nil, err
		}
	}
	if len(b) > 128*1024 {
		return nil, errors.New("Riot certificate exceeds size limit")
	}
	roots = x509.NewCertPool()
	if !roots.AppendCertsFromPEM(b) {
		return nil, errors.New("Riot certificate is not a valid PEM certificate")
	}
	_ = os.WriteFile(path, b, 0600)
	return roots, nil
}
func riotHTTPClient(roots *x509.CertPool) *http.Client {
	// The connection is always to 127.0.0.1:2999. Some Riot game certificates
	// lack an IP SAN. Validate the complete chain against *only Riot's root*.
	// We deliberately do not turn off verification for external HTTPS requests.
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		IdleConnTimeout: 30 * time.Second, MaxIdleConns: 8, MaxIdleConnsPerHost: 4, MaxConnsPerHost: 6,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, VerifyConnection: func(s tls.ConnectionState) error {
			if len(s.PeerCertificates) == 0 {
				return errors.New("missing Riot game certificate")
			}
			opts := x509.VerifyOptions{Roots: roots, Intermediates: x509.NewCertPool(), CurrentTime: time.Now()}
			for _, c := range s.PeerCertificates[1:] {
				opts.Intermediates.AddCert(c)
			}
			_, err := s.PeerCertificates[0].Verify(opts)
			if err != nil {
				return fmt.Errorf("Riot certificate validation failed: %w", err)
			}
			return nil
		}}}
	return &http.Client{Timeout: 5 * time.Second, Transport: transport, CheckRedirect: rejectRedirect}
}
func readGame(ctx context.Context, client *http.Client) (map[string]any, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", riotAPI, nil)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Riot API returned HTTP %d", resp.StatusCode)
	}
	var out map[string]any
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 3*1024*1024))
	if err := decoder.Decode(&out); err != nil {
		return nil, fmt.Errorf("Riot data not ready: %w", err)
	}
	return out, nil
}

// Neither companion credentials nor Riot's loopback-only TLS exception may
// follow redirects to another endpoint (including another local port).
func rejectRedirect(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
func backendHTTPClient() *http.Client {
	return &http.Client{Timeout: 7 * time.Second, CheckRedirect: rejectRedirect}
}
func healthCheck(ctx context.Context, c Config, client *http.Client) error {
	req, _ := http.NewRequestWithContext(ctx, "GET", c.EBSURL+"/health", nil)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach backend: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("backend health HTTP %d", resp.StatusCode)
	}
	var body struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body); err != nil || body.Status != "ok" {
		return errors.New("backend /health did not return status ok")
	}
	return nil
}
func publish(ctx context.Context, c Config, client *http.Client, snapshot any, session RiftboardSession) error {
	b, err := json.Marshal(map[string]any{"snapshot": snapshot, "session": session})
	if err != nil {
		return err
	}
	target := fmt.Sprintf("%s/api/scoreboard/%s", c.EBSURL, url.PathEscape(c.ChannelID))
	req, err := http.NewRequestWithContext(ctx, "POST", target, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("backend connection failed: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != 202 {
		return fmt.Errorf("backend HTTP %d (check Falix .env CHANNEL_TOKENS and backend URL)", resp.StatusCode)
	}
	return nil
}
func shouldStop() bool { _, err := os.Stat(stopPath()); return err == nil }
func sleepUntilNext(ctx context.Context, ms int) bool {
	end := time.NewTimer(time.Duration(ms) * time.Millisecond)
	defer end.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-end.C:
		return true
	}
}
func worker() {
	release, err := acquireSingleInstance()
	if err != nil {
		log.Println("Already running or cannot acquire lock:", err)
		return
	}
	defer release()
	enableLogging()
	_ = os.Remove(stopPath())
	runCtx, cancelRun := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancelRun()
	go func() {
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				if shouldStop() {
					cancelRun()
					return
				}
			}
		}
	}()
	c, err := readConfig()
	if err != nil {
		writeStatus("error", "Setup needed: "+err.Error(), 0)
		return
	}
	// One W/L record per League account (1.5.5+); the logged-in account's is published.
	accounts, restored := newAccountSessions(time.Now().UTC(), recoveryScopeForConfig(c), true)
	session := accounts.Active()
	recovery := &ResultRecoveryDiagnostic{SessionRestored: restored}
	rankDiag := &RankDiagnostic{}
	if restored {
		log.Println("Recovered previous match results and unresolved match state")
	}
	questHistory := newQuestPurchaseTracker()
	junglePets := newJunglePetTracker()
	champions := newChampionLock()
	controls := newLocalQuestControls()
	controlServer, controlError := startQuestControls(controls)
	if controlError != nil {
		log.Println("Local quest control page unavailable:", controlError)
	}
	defer stopQuestControls(controlServer)
	writeStatus("starting", "Connecting to Riot and backend...", 0)
	log.Printf("Riftboard %s, channel %s, server %s", version, c.ChannelID, c.EBSURL)
	var roots *x509.CertPool
	for roots == nil {
		if runCtx.Err() != nil {
			_ = os.Remove(stopPath())
			writeStatus("stopped", "Stopped by user", 0)
			return
		}
		roots, err = getCertificate(runCtx)
		if err != nil {
			writeStatus("error", "Riot certificate download failed; retrying in 20 seconds: "+summarizeError(err), 0)
			log.Println("Riot certificate:", err)
			_ = sleepUntilNext(runCtx, 20000)
		}
	}
	riotClient := riotHTTPClient(roots)
	backendClient := backendHTTPClient()
	defer riotClient.CloseIdleConnections()
	defer backendClient.CloseIdleConnections()
	defer localLCUClient().CloseIdleConnections()
	if err := healthCheck(runCtx, c, backendClient); err != nil {
		log.Println("Backend health warning:", err)
	}
	var live bool
	var lastSessionHeartbeat time.Time
	var lastGood time.Time
	var lastError string
	var lastHistoryCheck time.Time
	var lastGameflowCheck time.Time
	var lastRankCheck time.Time
	// Poll even while the game process is still loading or port 2999 is down.
	// This is the earliest verified signal of a ranked match starting.
	pollGameflow := func() {
		if time.Since(lastGameflowCheck) < 6*time.Second {
			return
		}
		lastGameflowCheck = time.Now()
		recovery.GameflowChecks++
		flowCtx, flowCancel := context.WithTimeout(runCtx, 3500*time.Millisecond)
		defer flowCancel()
		if flow, e := readLCUGameflow(flowCtx); e == nil {
			recovery.GameflowSuccesses++
			recovery.GameflowLastError = ""
			session.ObserveGameflow(flow)
		} else {
			recovery.GameflowLastError = recoveryErrorKind(e)
		}
	}
	for {
		if runCtx.Err() != nil {
			_ = os.Remove(stopPath())
			break
		}
		started := time.Now()
		if accounts.CheckAccount(runCtx, time.Now().UTC(), false) {
			session = accounts.Active()
		}
		ctx, cancel := context.WithTimeout(runCtx, 7*time.Second)
		raw, fetchErr := readGame(ctx, riotClient)
		cancel()
		if fetchErr == nil {
			// Recover additional role quest item slots using Riot per-player items when available.
			questCtx, questCancel := context.WithTimeout(runCtx, 1800*time.Millisecond)
			enrichRoleQuestItems(questCtx, riotClient, raw)
			questCancel()
			questHistory.Observe(raw, time.Now())
			questHistory.Decorate(raw)
			controls.resetMatch(questHistory.history)
			controls.Decorate(raw)
			// 1.5.10: don't track the loading screen as a match. Its clock (or a long
			// load) looked like a second match, which history recovery later filled
			// with the real game's result: a duplicate loss with no stats.
			if matchHasStarted(raw) {
				session.Observe(raw, time.Now().UTC())
			}
			pollGameflow()
			// Remember the previous end-screen game ID during play, so a
			// surrender result can be verified later if port 2999 closes
			// before Riot emits the final GameEnd event.
			if !session.eogBaselineKnown {
				recovery.EndScreenChecks++
				lcuCtx, lcuCancel := context.WithTimeout(runCtx, 3500*time.Millisecond)
				if stats, e := readLCUPostGame(lcuCtx); e == nil {
					recovery.EndScreenSuccesses++
					recovery.EndScreenLastError = ""
					if session.ObservePostGame(stats, true, time.Now().UTC()) {
						recovery.RecoveredResults++
					}
				} else {
					recovery.EndScreenLastError = recoveryErrorKind(e)
				}
				lcuCancel()
			}
			snap, err := normalizeGame(raw, time.Now())
			if err == nil && !matchHasStarted(raw) {
				// Loading screen: League's API is up, but the match hasn't started.
				// Keep the board hidden (clear any previous match) until GameStart.
				if time.Since(lastSessionHeartbeat) >= 2*time.Second {
					hbCtx, hbCancel := context.WithTimeout(runCtx, 7*time.Second)
					if perr := publish(hbCtx, c, backendClient, nil, session.Session); perr == nil {
						lastSessionHeartbeat = time.Now()
					}
					hbCancel()
				}
				live = false
				writeStatus("waiting", "Match loading • the scoreboard appears when the game starts", 0)
			} else if err == nil {
				// Region chosen by the streamer in Setup, for viewers' OP.GG links.
				snap.Platform = c.Region
				champions.Apply(&snap) // before pets: their memory is keyed by champion
				junglePets.Apply(&snap)
				publishCtx, publishCancel := context.WithTimeout(runCtx, 7*time.Second)
				err = publish(publishCtx, c, backendClient, snap, session.Session)
				if err == nil {
					lastSessionHeartbeat = time.Now()
				}
				publishCancel()
				if err == nil {
					live = true
					lastGood = time.Now()
					lastError = ""
					writeStatus("live", fmt.Sprintf("Live game connected • %d players", len(snap.Players)), len(snap.Players))
				} else {
					writeStatus("error", err.Error(), 0)
					if err.Error() != lastError {
						log.Println(err)
						lastError = err.Error()
					}
				}
			} else {
				fetchErr = err
			}
		}
		if fetchErr != nil {
			var backendErr error
			pollGameflow()
			if time.Since(lastHistoryCheck) > 15*time.Second {
				lastHistoryCheck = time.Now()
				recovery.CheckHistory(session, runCtx)
			}

			// Surrenders can terminate 2999 before the final event is seen.
			// Use only a verified result from the local League Client, and
			// reject a result that predates this in-progress match.
			recovery.EndScreenChecks++
			lcuCtx, lcuCancel := context.WithTimeout(runCtx, 3500*time.Millisecond)
			if stats, e := readLCUPostGame(lcuCtx); e == nil {
				recovery.EndScreenSuccesses++
				recovery.EndScreenLastError = ""
				if session.ObservePostGame(stats, false, time.Now().UTC()) {
					recovery.RecoveredResults++
				}
			} else {
				recovery.EndScreenLastError = recoveryErrorKind(e)
			}
			lcuCancel()
			if live && time.Since(lastGood) > 8*time.Second {
				cl, cc := context.WithTimeout(runCtx, 7*time.Second)
				err := publish(cl, c, backendClient, nil, session.Session)
				if err == nil {
					lastSessionHeartbeat = time.Now()
				}
				cc()
				if err == nil {
					live = false
				} else {
					backendErr = err
					log.Println("Clear failed:", err)
				}
			}
			// Keep session stats available between games, including a fresh
			// 0-0 session immediately after launching the companion.
			if !live && time.Since(lastSessionHeartbeat) >= 5*time.Second {
				hbCtx, hbCancel := context.WithTimeout(runCtx, 7*time.Second)
				if err := publish(hbCtx, c, backendClient, nil, session.Session); err == nil {
					lastSessionHeartbeat = time.Now()
				} else {
					backendErr = err
				}
				hbCancel()
			}
			if backendErr != nil {
				writeStatus("error", backendErr.Error(), 0)
			} else if !live {
				msg := "Waiting for League of Legends match"
				if !isNoGameError(fetchErr) {
					msg = "Game data unavailable: " + summarizeError(fetchErr)
				}
				writeStatus("waiting", msg, 0)
			} else {
				writeStatus("reconnecting", "Match temporarily unreachable; retrying...", 0)
			}
			if fetchErr.Error() != lastError {
				log.Println(fetchErr)
				lastError = fetchErr.Error()
			}
		}
		// A streamer may leave one match and join another before history is
		// published. Keep reconciling unfinished prior games while the new
		// game's live API is running.
		if (len(session.pending) > 0 || session.HasUnknownCompletedQueues()) && time.Since(lastHistoryCheck) > 15*time.Second {
			lastHistoryCheck = time.Now()
			recovery.CheckHistory(session, runCtx)
		}
		// The logged-in account's rank updates after Riot publishes a ranked
		// match result; keep refreshing through client crashes/restarts.
		if time.Since(lastRankCheck) >= 12*time.Second {
			lastRankCheck = time.Now()
			// Re-check the account right before reading rank, so one account's LP can
			// never land in another account's record after a switch.
			if accounts.CheckAccount(runCtx, time.Now().UTC(), true) {
				session = accounts.Active()
			}
			rc, cancel := context.WithTimeout(runCtx, 3500*time.Millisecond)
			ranked, method, readErr := readLCURankedStatsWithSource(rc)
			rankDiag.RecordRead(method, readErr, ranked)
			if readErr == nil {
				session.ObserveRankedStats(ranked)
			}
			cancel()
		}
		// Always persist pending matches: a Riftboard/League Client restart must
		// not erase games awaiting a verified win/loss from Riot.
		if e := session.saveRecoveryState(); e != nil {
			log.Printf("Session state save failed: %s", recoveryErrorKind(e))
		}
		recovery.Write(session)
		rankDiag.Write(session)
		delay := time.Duration(c.PollMS)*time.Millisecond - time.Since(started)
		if delay < 250*time.Millisecond {
			delay = 250 * time.Millisecond
		}
		if !sleepUntilNext(runCtx, int(delay/time.Millisecond)) {
			break
		}
	}
	_ = session.saveRecoveryState()
	recovery.Write(session)
	rankDiag.Write(session)
	if live {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = publish(ctx, c, backendClient, nil, session.Session)
		cancel()
	}
	_ = os.Remove(stopPath())
	writeStatus("stopped", "Stopped by user", 0)
	log.Println("Stopped")
}
func summarizeError(err error) string {
	s := err.Error()
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}
func isNoGameError(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "connection refused") || strings.Contains(s, "connectex") || strings.Contains(s, "actively refused")
}
func main() {
	if liveTestBuild {
		runLiveTest()
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--run" {
		worker()
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println("Riftboard Companion " + version)
		return
	}
	if err := setup(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		showError(err.Error())
	}
}

func historyForCurrentSummoner(payload map[string]any) []VerifiedMatch {
	ctx, cancel := context.WithTimeout(context.Background(), 3000*time.Millisecond)
	defer cancel()
	current, _ := readLCUCurrentSummoner(ctx)
	return parseVerifiedHistoryForSummoner(payload, current)
}
