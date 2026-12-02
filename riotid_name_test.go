package main

import (
	"encoding/json"
	"testing"
	"time"
)

// "Hide Other Player's Names" on, streamer mode off: names may arrive without their #TAG
// in riotId while the tag is in riotIdTagLine.
func TestRiotIDRebuiltFromGameNameAndTagLine(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{
      "activePlayer":{"riotId":"Me#NA1","riotIdGameName":"Me"},"gameData":{"gameTime":120},
      "allPlayers":[
        {"riotId":"Me#NA1","riotIdGameName":"Me","riotIdTagLine":"NA1","championName":"Ahri","team":"ORDER","scores":{}},
        {"riotId":"quiet nights","riotIdGameName":"quiet nights","riotIdTagLine":"EUW","championName":"Zed","team":"CHAOS","scores":{}},
        {"riotId":"","riotIdGameName":"Solo","riotIdTagLine":"#KR1","championName":"Lee Sin","team":"CHAOS","scores":{}},
        {"riotId":"OnlyName","championName":"Jinx","team":"CHAOS","scores":{}},
        {"riotId":"","riotIdGameName":"","riotIdTagLine":"NA1","summonerName":"","championName":"Thresh","team":"CHAOS","scores":{}}
      ]}`), &raw); err != nil {
		t.Fatal(err)
	}
	snap, err := normalizeGame(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Me#NA1", "quiet nights#EUW", "Solo#KR1", "OnlyName", "Thresh"}
	for i, w := range want {
		if snap.Players[i].Name != w {
			t.Errorf("player %d: got %q want %q", i, snap.Players[i].Name, w)
		}
	}
	if !snap.Players[0].Active || snap.Players[1].Active {
		t.Errorf("active player detection changed: %+v", snap.Players[:2])
	}
}
