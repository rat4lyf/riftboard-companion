package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const sampleRaw = `{
 "activePlayer":{"riotId":"Ninkey#NA1"},
 "gameData":{"gameMode":"CLASSIC","mapName":"Map11","gameTime":603.5},
 "allPlayers":[
  {"riotId":"Ninkey#NA1","championName":"Gwen","position":"TOP","team":"ORDER","level":9,"scores":{"kills":2,"deaths":1,"assists":3,"creepScore":94},"items":[{"itemID":1054,"displayName":"Doran's Shield","count":1,"slot":0}],"summonerSpells":{"summonerSpellOne":{"displayName":"Teleport"},"summonerSpellTwo":{"displayName":"Flash"}},"runes":{"keystone":{"id":8010,"displayName":"Conqueror"}}},
  {"riotId":"Opponent#NA1","championName":"Aatrox","team":"CHAOS","level":9,"scores":{"kills":3,"deaths":2,"assists":0,"creepScore":90},"items":[{"itemID":1055,"displayName":"Doran's Blade","count":1,"slot":0}]}
 ],
 "events":{"Events":[{"EventName":"DragonKill","KillerName":"Ninkey#NA1","DragonType":"Fire"},{"EventName":"BaronKill","KillerName":"Opponent#NA1"},{"EventName":"TurretKilled","TurretKilled":"Turret_T1_TOrder_Top"}]}
}`

func TestNormalizePayload(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(sampleRaw), &raw); err != nil {
		t.Fatal(err)
	}
	s, err := normalizeGame(raw, time.UnixMilli(1750000000000))
	if err != nil {
		t.Fatal(err)
	}
	if s.Status != "live" || s.GameTime != 603.5 || len(s.Players) != 2 || s.ActivePlayer != "Ninkey#NA1" {
		t.Fatalf("bad snapshot: %+v", s)
	}
	if !s.Players[0].Active || s.Players[0].Items[0].ID != 1054 || s.Players[0].Position != "TOP" || s.Players[0].Spells[0] != "Teleport" {
		t.Errorf("invalid player normalization: %+v", s.Players[0])
	}
	if s.Blue.Kills != 2 || s.Red.Kills != 3 || len(s.Blue.Dragons) != 1 || s.Red.Barons != 1 || s.Red.Towers != 1 {
		t.Errorf("wrong objectives %+v %+v", s.Blue, s.Red)
	}
	b, err := json.Marshal(map[string]any{"snapshot": s})
	if err != nil {
		t.Fatal(err)
	}
	for _, str := range []string{`"keystoneId":8010`, `"spells":["Teleport","Flash"]`, `"capturedAt":1750000000000`, `"status":"live"`} {
		if !strings.Contains(string(b), str) {
			t.Errorf("payload missing %q: %s", str, string(b))
		}
	}
}
func TestIncompleteRoster(t *testing.T) {
	_, err := normalizeGame(map[string]any{"allPlayers": []any{map[string]any{}}}, time.Now())
	if err == nil {
		t.Fatal("expected roster validation error")
	}
}
func TestPublicBackendContract(t *testing.T) {
	secret := "the-test-token-is-long-enough"
	var sawLive bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "Unauthorized", 401)
			return
		}
		var req map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if len(req["session"]) == 0 {
			t.Fatal("session missing from companion uploads")
		}
		if string(req["snapshot"]) != "null" {
			sawLive = true
		}
		w.WriteHeader(202)
	}))
	defer srv.Close()
	c := Config{ChannelID: "123456", Token: secret, EBSURL: srv.URL, PollMS: 2000}
	if err := healthCheck(context.Background(), c, srv.Client()); err != nil {
		t.Fatal(err)
	}
	if err := publish(context.Background(), c, srv.Client(), map[string]any{"status": "live"}, newSessionTracker(time.Now()).Session); err != nil {
		t.Fatal(err)
	}
	if !sawLive {
		t.Fatal("live snapshot not sent")
	}
	if err := publish(context.Background(), c, srv.Client(), nil, newSessionTracker(time.Now()).Session); err != nil {
		t.Fatal(err)
	}
}
func TestObjectiveTrackingBothSides(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{
       "activePlayer":{"riotId":"Ninkey#NA1"},
       "gameData":{"gameTime":1660,"gameMode":"CLASSIC"},
       "allPlayers":[
          {"riotId":"Ninkey#NA1","riotIdGameName":"Ninkey","team":"ORDER","scores":{}},
          {"riotId":"Enemy#NA1","riotIdGameName":"Enemy","team":"CHAOS","scores":{}}
       ],
       "events":{"Events":[
          {"EventName":"HordeKill","EventID":1,"KillerName":"Ninkey"},
          {"EventName":"HordeKill","EventID":2,"KillerName":"Ninkey#NA1"},
          {"EventName":"HordeKill","EventID":3,"KillerName":"Enemy#NA1"},
          {"EventName":"DragonKill","KillerName":"Ninkey","DragonType":"Air"},
          {"EventName":"DragonKill","KillerName":"Enemy","DragonType":"Earth"},
          {"EventName":"HeraldKill","KillerName":"Ninkey"},
          {"EventName":"BaronKill","KillerName":"Enemy"},
          {"EventName":"HordeKill","KillerName":"Unknown"},
          {"EventName":"DragonKill","KillerName":"Minion"}
       ]}
    }`), &raw); err != nil {
		t.Fatal(err)
	}
	sn, err := normalizeGame(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if sn.Blue.Grubs != 2 || sn.Red.Grubs != 1 {
		t.Errorf("wrong grubs blue=%d red=%d", sn.Blue.Grubs, sn.Red.Grubs)
	}
	if len(sn.Blue.Dragons) != 1 || sn.Blue.Dragons[0] != "Cloud" || len(sn.Red.Dragons) != 1 || sn.Red.Dragons[0] != "Mountain" {
		t.Errorf("wrong dragons: %v %v", sn.Blue.Dragons, sn.Red.Dragons)
	}
	if sn.Blue.Heralds != 1 || sn.Red.Heralds != 0 || sn.Blue.Barons != 0 || sn.Red.Barons != 1 {
		t.Errorf("wrong big objectives: blue=%+v red=%+v", sn.Blue, sn.Red)
	}
	payload, _ := json.Marshal(sn)
	if !strings.Contains(string(payload), `"grubs":2`) {
		t.Errorf("missing grubs in upload payload: %s", string(payload))
	}
}

func TestObjectiveTeamFromAssisters(t *testing.T) {
	var raw map[string]any
	json.Unmarshal([]byte(`{"allPlayers":[{"riotId":"Ninkey#NA1","team":"ORDER"},{"riotId":"Enemy#NA1","team":"CHAOS"}],"events":{"Events":[
       {"EventName":"HordeKill","KillerName":"NeutralNPC","Assisters":["Ninkey#NA1"]},
       {"EventName":"HordeKill","KillerName":"NeutralNPC","Assisters":["Ninkey#NA1","Enemy#NA1"]}
    ]}}`), &raw)
	s, err := normalizeGame(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if s.Blue.Grubs != 1 || s.Red.Grubs != 0 {
		t.Errorf("invalid assists attribution: %+v %+v", s.Blue, s.Red)
	}
}

func TestRespawnTimerAndObservedJunglerCS(t *testing.T) {
	var raw map[string]any
	err := json.Unmarshal([]byte(`{"allPlayers":[
      {"riotId":"Ninkey#NA1","team":"ORDER","position":"JUNGLE","isDead":true,"respawnTimer":27.6,"scores":{"creepScore":80}},
      {"riotId":"Enemy#NA1","team":"CHAOS","position":"JUNGLE","isDead":false,"scores":{"creepScore":28}}
  ]}`), &raw)
	if err != nil {
		t.Fatal(err)
	}
	sn, err := normalizeGame(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !sn.Players[0].Dead || sn.Players[0].RespawnTimer != 27.6 {
		t.Fatalf("missing respawn data %+v", sn.Players[0])
	}
	if sn.Players[1].CS != 28 {
		t.Fatalf("must preserve Riot-reported enemy CS without guessing: %+v", sn.Players[1])
	}
}

func TestDragonSoulOnlyAfterFourthElementalForOneTeam(t *testing.T) {
	history := []DragonTake{{Team: "BLUE", Type: "Cloud"}, {Team: "RED", Type: "Mountain"}, {Team: "BLUE", Type: "Chemtech"}, {Team: "BLUE", Type: "Chemtech"}}
	if inferSoul(history) != nil {
		t.Fatal("3 blue elemental drakes must NOT grant soul")
	}
	history = append(history, DragonTake{Team: "RED", Type: "Chemtech"})
	if inferSoul(history) != nil {
		t.Fatal("3 blue / 2 red must NOT grant soul")
	}
	history = append(history, DragonTake{Team: "BLUE", Type: "Chemtech"})
	if got := inferSoul(history); got == nil || *got != "Chemtech" {
		t.Fatalf("fourth blue elemental should grant Chemtech soul: %v", got)
	}
	history = append(history, DragonTake{Team: "RED", Type: "Elder"})
	if got := inferSoul(history); got == nil || *got != "Chemtech" {
		t.Fatal("Elder must not change soul state")
	}
	redHistory := []DragonTake{{Team: "BLUE", Type: "Mountain"}, {Team: "RED", Type: "Cloud"}, {Team: "RED", Type: "Ocean"}, {Team: "RED", Type: "Ocean"}, {Team: "RED", Type: "Ocean"}}
	if got := inferSoul(redHistory); got == nil || *got != "Ocean" {
		t.Fatalf("red team fourth must grant Ocean soul: %v", got)
	}
}
