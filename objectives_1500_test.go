package main

import (
	"encoding/json"
	"testing"
	"time"
)

func TestObjectiveEventsCarryRiotEventTimes(t *testing.T) {
	var raw map[string]any
	err := json.Unmarshal([]byte(`{
	  "activePlayer":{"riotId":"A#NA1"},"gameData":{"gameTime":1300},
	  "allPlayers":[
	    {"riotId":"A#NA1","championName":"Ahri","team":"ORDER"},
	    {"riotId":"B#NA1","championName":"Zed","team":"CHAOS"}],
	  "events":{"Events":[
	    {"EventName":"DragonKill","EventTime":330.5,"DragonType":"Fire","KillerName":"A"},
	    {"EventName":"HordeKill","EventTime":500,"KillerName":"B#NA1"},
	    {"EventName":"HeraldKill","EventTime":950,"KillerName":"SRU_Minion"},
	    {"EventName":"DragonKill","EventTime":1250,"DragonType":"Elder","KillerName":"B"},
	    {"EventName":"BaronKill","EventTime":1290,"KillerName":"A"},
	    {"EventName":"ChampionKill","EventTime":1295,"KillerName":"A","VictimName":"B"}]}}`), &raw)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := normalizeGame(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	want := []ObjectiveEvent{
		{Kind: "dragon", Time: 330.5, Team: "BLUE", DragonType: "Infernal"},
		{Kind: "grub", Time: 500, Team: "RED"},
		{Kind: "herald", Time: 950}, // unattributed kill still restarts the timer
		{Kind: "elder", Time: 1250, Team: "RED", DragonType: "Elder"},
		{Kind: "baron", Time: 1290, Team: "BLUE"},
	}
	if len(snap.ObjectiveEvents) != len(want) {
		t.Fatalf("events: %+v", snap.ObjectiveEvents)
	}
	for i := range want {
		if snap.ObjectiveEvents[i] != want[i] {
			t.Fatalf("event %d = %+v, want %+v", i, snap.ObjectiveEvents[i], want[i])
		}
	}
	if snap.Blue.Heralds != 0 || snap.Red.Heralds != 0 {
		t.Fatal("unattributed herald must not change team counts")
	}
	body, _ := json.Marshal(snap)
	var decoded map[string]any
	_ = json.Unmarshal(body, &decoded)
	if _, ok := decoded["platform"]; ok {
		t.Fatal("empty platform must be omitted for older backends")
	}
}

func TestRegionSettingDefaultsToNAAndValidates(t *testing.T) {
	base := Config{ChannelID: "123", Token: "0123456789abcdef0123", EBSURL: "https://x.falix.org"}
	c, err := validateConfig(base)
	if err != nil || c.Region != "NA1" {
		t.Fatalf("default region = %q, %v", c.Region, err)
	}
	base.Region = "euw1"
	if c, err = validateConfig(base); err != nil || c.Region != "EUW1" {
		t.Fatalf("EUW1 = %q, %v", c.Region, err)
	}
	base.Region = "PBE1"
	if _, err = validateConfig(base); err == nil {
		t.Fatal("unknown region must be rejected")
	}
	if leagueRegions[0].Platform != defaultRegion || regionIndex("NA1") != 0 || regionIndex("") != 0 || leagueRegions[regionIndex("KR")].Platform != "KR" {
		t.Fatal("dropdown must list NA first and select it by default")
	}
}

func TestRegionSurvivesSettingsRoundTrip(t *testing.T) {
	identity := func(b []byte) ([]byte, error) { return append([]byte(nil), b...), nil }
	data, err := encodeSettings(Config{ChannelID: "1", Token: "0123456789abcdef0123", EBSURL: "https://x.falix.org", PollMS: 2000, Region: "EUN1"}, identity)
	if err != nil {
		t.Fatal(err)
	}
	c, err := decodeSettings(data, identity)
	if err != nil || c.Region != "EUN1" {
		t.Fatalf("round trip region = %q, %v", c.Region, err)
	}
	// Settings saved by 1.4.x have no region; validation then defaults to NA.
	old, _ := decodeSettings([]byte(`{"channelId":"1","token":"0123456789abcdef0123","ebsUrl":"https://x.falix.org","pollMs":2000}`), identity)
	if v, err := validateConfig(old); err != nil || v.Region != "NA1" {
		t.Fatalf("legacy settings region = %q, %v", v.Region, err)
	}
}
