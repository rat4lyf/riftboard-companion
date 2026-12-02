package main

import (
	"os"
	"testing"
	"time"
)

func addResult(t *SessionTracker, key, outcome string, at time.Time) {
	t.Session.Results = append(t.Session.Results, SessionMatchResult{MatchKey: key, Outcome: outcome, CompletedAt: at.UnixMilli()})
	t.seen[key] = true
}

func TestAccountsKeepSeparateRecordsAndSwitchBack(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	now := time.Now().UTC()
	a, _ := newAccountSessions(now, "scope", true)
	A, B := accountKey("scope", "puuid-A"), accountKey("scope", "puuid-B")

	// First account seen: an empty startup record just becomes A's.
	if !a.Switch(A, now) {
		t.Fatal("switching from the unknown startup record to A should report a change")
	}
	addResult(a.Active(), "m1", "W", now)
	addResult(a.Active(), "m2", "W", now)
	firstA := a.Active().Session.ID

	// Streamer logs into B: B starts at 0-0, A's 2-0 is kept.
	later := now.Add(time.Minute)
	if !a.Switch(B, later) || a.Active().Summary() != "0W-0L" {
		t.Fatalf("B should start fresh, got %s", a.Active().Summary())
	}
	addResult(a.Active(), "m3", "L", later)
	if a.Active().Session.ActiveSince != later.UnixMilli() {
		t.Fatal("ActiveSince must mark when B became the published record")
	}

	// Back to A: A's record (and session ID) returns; ActiveSince is newer than B's.
	evenLater := later.Add(time.Minute)
	if !a.Switch(A, evenLater) {
		t.Fatal("switch back to A not reported")
	}
	if a.Active().Summary() != "2W-0L" || a.Active().Session.ID != firstA {
		t.Fatalf("A's record lost: %s id=%s", a.Active().Summary(), a.Active().Session.ID)
	}
	if a.Active().Session.ActiveSince <= later.UnixMilli() {
		t.Fatal("switching back must refresh ActiveSince so the backend accepts it")
	}
	if a.Switch(A, evenLater) {
		t.Fatal("same account must not count as a switch")
	}
}

func TestAccountsSurviveACompanionRestart(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	now := time.Now().UTC()
	A, B := accountKey("scope", "puuid-A"), accountKey("scope", "puuid-B")
	a, _ := newAccountSessions(now, "scope", true)
	a.Switch(A, now)
	addResult(a.Active(), "a1", "W", now)
	_ = a.Active().saveRecoveryState()
	a.Switch(B, now) // saves A
	addResult(a.Active(), "b1", "L", now)
	addResult(a.Active(), "b2", "L", now)
	_ = a.Active().saveRecoveryState()

	// Restart: the startup record is empty until the client reports B again.
	r, restored := newAccountSessions(now.Add(time.Minute), "scope", true)
	if restored || r.Active().Summary() != "0W-0L" {
		t.Fatalf("startup record should be empty (legacy file migrated): %s", r.Active().Summary())
	}
	r.Switch(B, now.Add(time.Minute))
	if r.Active().Summary() != "0W-2L" {
		t.Fatalf("B's saved record not restored: %s", r.Active().Summary())
	}
	r.Switch(A, now.Add(2*time.Minute))
	if r.Active().Summary() != "1W-0L" {
		t.Fatalf("A's saved record not restored: %s", r.Active().Summary())
	}
}

func TestAccountsMigratePre155RecordToTheFirstAccount(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	now := time.Now().UTC()
	// A 1.5.3 companion saved today's 1-1 in the single legacy file.
	old := newSessionTracker(now)
	old.recoveryScope = "scope"
	addResult(old, "x1", "W", now)
	addResult(old, "x2", "L", now)
	if err := old.saveRecoveryState(); err != nil {
		t.Fatal(err)
	}
	a, restored := newAccountSessions(now, "scope", true)
	if !restored || a.Active().Summary() != "1W-1L" {
		t.Fatalf("legacy record not restored at startup: %v %s", restored, a.Active().Summary())
	}
	A := accountKey("scope", "puuid-A")
	if a.Switch(A, now) {
		t.Fatal("claiming the startup record for the first account is not a visible switch")
	}
	if a.Active().Summary() != "1W-1L" || a.Active().account != A {
		t.Fatal("first account should keep today's legacy record")
	}
	if _, err := os.Stat(sessionStatePathFor("")); !os.IsNotExist(err) {
		t.Fatal("legacy file should be migrated away so another account cannot claim it")
	}
	if _, err := os.Stat(sessionStatePathFor(A)); err != nil {
		t.Fatal("per-account file missing after migration")
	}
}

func TestAccountKeyIsStableAndNotThePUUID(t *testing.T) {
	k := accountKey("scope", "some-puuid")
	if k != accountKey("scope", "some-puuid") || k == accountKey("scope", "other") || len(k) != 24 {
		t.Fatalf("bad key %q", k)
	}
	if k == "some-puuid" {
		t.Fatal("PUUID must not be stored in the clear")
	}
}
