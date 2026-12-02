package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func questTestGame(secs float64, items []any) map[string]any {
	return map[string]any{"gameData": map[string]any{"gameTime": secs, "gameId": float64(111222333)}, "allPlayers": []any{
		map[string]any{"position": "BOTTOM", "team": "ORDER", "championName": "Jinx", "summonerName": "adc1", "items": items},
		map[string]any{"position": "BOTTOM", "team": "CHAOS", "championName": "Caitlyn", "summonerName": "adc2", "items": []any{}},
	}}
}
func TestProductionADCBootHistoryTransferUpgradeAndPersistence(t *testing.T) {
	tmp := t.TempDir()
	start := time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC)
	makeTracker := func() *QuestPurchaseTracker { return &QuestPurchaseTracker{file: filepath.Join(tmp, "cache.json")} }
	tr := makeTracker()
	boots := []any{map[string]any{"slot": float64(2), "itemID": float64(1001), "displayName": "Boots", "count": float64(1)}}
	g := questTestGame(290, boots)
	tr.Observe(g, start.Add(290*time.Second))
	tr.Decorate(g)
	if len(list(object(list(g["allPlayers"])[0])["items"])) != 1 {
		t.Fatal("boots moved before quest")
	}
	upgrade := []any{map[string]any{"slot": float64(2), "itemID": float64(3006), "displayName": "Berserker's Greaves", "count": float64(1)}}
	g = questTestGame(355, upgrade)
	tr.Observe(g, start.Add(355*time.Second))
	for _, sec := range []float64{405, 407, 409} {
		g = questTestGame(sec, []any{})
		tr.Observe(g, start.Add(time.Duration(sec)*time.Second))
	}
	tr.Decorate(g)
	p := object(list(g["allPlayers"])[0])
	if len(list(p["items"])) != 1 {
		t.Fatal("missing reconstructed boots")
	}
	got := object(list(p["items"])[0])
	if nn(got["itemID"]) != 3006 || nn(got["slot"]) != 7 {
		t.Fatalf("bad reconstructed boots %+v", got)
	}
	red := object(list(g["allPlayers"])[1])
	if len(list(red["items"])) != 0 {
		t.Fatal("invented opponent boots")
	}
	if b, e := json.Marshal(tr.history); e != nil || len(b) == 0 {
		t.Fatal("cache unusable")
	}
	next := makeTracker()
	next.restored = &tr.history
	g = questTestGame(420, []any{})
	next.Observe(g, start.Add(420*time.Second))
	next.Decorate(g)
	if nn(object(list(object(list(g["allPlayers"])[0])["items"])[0])["itemID"]) != 3006 {
		t.Fatal("restart lost boots")
	}
	// New match reset must not carry over a previous game's boots.
	fresh := questTestGame(30, []any{})
	next.Observe(fresh, start.Add(2*time.Hour))
	next.Decorate(fresh)
	if len(list(object(list(fresh["allPlayers"])[0])["items"])) != 0 {
		t.Fatal("carried boots into new match")
	}
}
func TestProductionSummonerNameFirst(t *testing.T) {
	calls := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Query().Get("riotId"))
		if r.URL.Query().Get("riotId") != "legacyName" {
			http.Error(w, "bad ID", 400)
			return
		}
		_ = json.NewEncoder(w).Encode([]any{map[string]any{"itemID": float64(2055), "slot": float64(7), "count": float64(2)}})
	}))
	defer srv.Close()
	p := map[string]any{"position": "UTILITY", "team": "ORDER", "summonerName": "legacyName", "riotId": "Name#TAG", "items": []any{}}
	enrichRoleQuestItemsAt(context.Background(), srv.Client(), map[string]any{"allPlayers": []any{p}}, srv.URL)
	if len(calls) != 1 || calls[0] != "legacyName" {
		t.Fatalf("incorrect lookup %+v", calls)
	}
	if len(list(p["items"])) != 1 {
		t.Fatal("missed real wards")
	}
}
func TestProductionTenParticipantMatchHistoryUsesCurrentAccount(t *testing.T) {
	identities := []any{}
	participants := []any{}
	for i := 1; i <= 10; i++ {
		name := "other"
		if i == 6 {
			name = "myaccount"
		}
		identities = append(identities, map[string]any{"participantId": float64(i), "player": map[string]any{"puuid": name}})
		participants = append(participants, map[string]any{"participantId": float64(i), "stats": map[string]any{"win": i%2 == 0}})
	}
	history := map[string]any{"games": map[string]any{"games": []any{map[string]any{"gameId": float64(111222333), "gameCreation": float64(time.Now().Add(-30 * time.Minute).UnixMilli()), "gameDuration": float64(1600), "participantIdentities": identities, "participants": participants}}}}
	if len(parseVerifiedHistory(history)) != 0 {
		t.Fatal("ten identities without current account must be rejected")
	}
	got := parseVerifiedHistoryForSummoner(history, map[string]any{"puuid": "myaccount"})
	if len(got) != 1 || got[0].Outcome != "W" {
		t.Fatalf("expected verified win, got %+v", got)
	}
}
func TestExactGameIDEarlyExitRecovery(t *testing.T) {
	now := time.Now().UTC()
	tr := newSessionTracker(now.Add(-time.Hour))
	game := questTestGame(150, []any{})
	tr.Observe(game, now)
	if tr.currentGameID != "111222333" {
		t.Fatalf("game ID not captured: %s", tr.currentGameID)
	}
	wrong := VerifiedMatch{ID: "987654", CreatedAt: tr.matchStartEstimate, Duration: 300, Outcome: "L"}
	correct := VerifiedMatch{ID: "111222333", CreatedAt: tr.matchStartEstimate.Add(-5 * time.Minute), Duration: 1900, Outcome: "W"}
	if n := tr.ObserveHistory([]VerifiedMatch{wrong, correct}, now.Add(10*time.Second)); n != 1 {
		t.Fatalf("expected exact match recovery, got %d", n)
	}
	if len(tr.Session.Results) != 1 || tr.Session.Results[0].Outcome != "W" {
		t.Fatal("wrong result")
	}
}

func TestLocalQuestManualOverrideSupportAndADC(t *testing.T) {
	c := newLocalQuestControls()
	one := 1001
	two := 2
	if !c.set("BLUE:UTILITY", &two) || !c.set("BLUE:BOTTOM", &one) {
		t.Fatal("override rejected")
	}
	g := questTestGame(750, []any{map[string]any{"itemID": float64(3006), "displayName": "Berserker's Greaves", "slot": float64(7), "count": float64(1)}})
	c.Decorate(g)
	blue := object(list(g["allPlayers"])[0])
	items := list(blue["items"])
	if len(items) != 1 || nn(object(items[0])["itemID"]) != 1001 {
		t.Fatalf("manual ADC boots not applied %+v", items)
	}
	// Support is supplied independently of the ADC and only on BLUE.
	sup := map[string]any{"position": "UTILITY", "team": "ORDER", "items": []any{}}
	g["allPlayers"] = append(list(g["allPlayers"]), sup)
	c.Decorate(g)
	wards := list(sup["items"])
	if len(wards) != 1 || nn(object(wards[0])["itemID"]) != 2055 || nn(object(wards[0])["count"]) != 2 {
		t.Fatalf("manual ward not applied %+v", wards)
	}
	red := object(list(g["allPlayers"])[1])
	if len(list(red["items"])) != 0 {
		t.Fatal("opponent incorrectly overwritten")
	}
}
