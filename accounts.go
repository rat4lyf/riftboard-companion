package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"os"
	"strings"
	"time"
)

// AccountSessions keeps a separate W/L record (and ranked LP baseline) for every League
// account the streamer plays on, and publishes the record of whichever account is
// logged in to the League Client right now (1.5.5+).
//
// The account is identified by a local hash of its PUUID: the PUUID itself is never
// written to disk or sent to the backend.
type AccountSessions struct {
	scope     string
	persist   bool
	trackers  map[string]*SessionTracker
	active    *SessionTracker
	lastCheck time.Time
}

func accountKey(scope, puuid string) string {
	sum := sha256.Sum256([]byte("riftboard-account\n" + scope + "\n" + puuid))
	return hex.EncodeToString(sum[:12])
}

// newAccountSessions starts with today's pre-1.5.5 / account-unknown record (if any)
// until the League Client reports who is logged in.
func newAccountSessions(now time.Time, scope string, persist bool) (*AccountSessions, bool) {
	a := &AccountSessions{scope: scope, persist: persist, trackers: map[string]*SessionTracker{}}
	var restored bool
	if persist {
		a.active, restored = restoreAccountSession(now, scope, "")
	} else {
		a.active = newSessionTracker(now)
		a.active.recoveryScope = scope
	}
	a.active.Session.ActiveSince = now.UnixMilli()
	return a, restored
}

func (a *AccountSessions) Active() *SessionTracker { return a.active }

func trackerIsEmpty(t *SessionTracker) bool {
	return len(t.Session.Results) == 0 && len(t.pending) == 0 && t.currentMatchKey == "" && !t.sawOngoingGame
}

// Switch makes `account` (a hashed key) the active record. It returns true when the
// published record changed. Records are kept in memory for this run and saved per
// account, so switching back later shows that account's record again.
func (a *AccountSessions) Switch(account string, now time.Time) bool {
	if account == "" || account == a.active.account {
		return false
	}
	if a.active.account == "" {
		// The record started before we knew the account. If it already holds this
		// session's games they were played on the account now logged in: claim it.
		if !trackerIsEmpty(a.active) {
			a.active.account = account
			a.trackers[account] = a.active
			if a.persist {
				_ = a.active.saveRecoveryState()
				_ = os.Remove(sessionStatePathFor("")) // migrated to the per-account file
			}
			return false
		}
	} else if a.persist {
		_ = a.active.saveRecoveryState()
	}
	next, ok := a.trackers[account]
	if !ok {
		next, _ = a.load(account, now)
		a.trackers[account] = next
	}
	next.Session.ActiveSince = now.UnixMilli()
	previous := a.active.account
	a.active = next
	if a.persist && previous == "" {
		_ = os.Remove(sessionStatePathFor(""))
	}
	log.Printf("League account changed: showing that account's record (%s)", next.Summary())
	return true
}

func (a *AccountSessions) load(account string, now time.Time) (*SessionTracker, bool) {
	if a.persist {
		return restoreAccountSession(now, a.scope, account)
	}
	t := newSessionTracker(now)
	t.recoveryScope, t.account = a.scope, account
	return t, false
}

// CheckAccount reads the logged-in League account at most every 10 seconds and
// switches records when it changed. Errors (client closed, loading) keep the current one.
func (a *AccountSessions) CheckAccount(ctx context.Context, now time.Time, force bool) bool {
	if !force && time.Since(a.lastCheck) < 10*time.Second {
		return false
	}
	a.lastCheck = time.Now()
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	current, err := readLCUCurrentSummoner(cctx)
	if err != nil {
		return false
	}
	id := strings.TrimSpace(st(current["puuid"]))
	if id == "" {
		// Older clients: fall back to the Riot ID.
		name, tag := strings.TrimSpace(st(current["gameName"])), strings.TrimSpace(st(current["tagLine"]))
		if name == "" {
			return false
		}
		id = strings.ToLower(name + "#" + tag)
	}
	return a.Switch(accountKey(a.scope, id), now)
}
