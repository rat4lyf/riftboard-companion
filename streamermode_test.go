package main

import (
    "encoding/json"
    "testing"
    "time"
)

func TestStreamerModePlayerNameFallback(t *testing.T) {
    var raw map[string]any
    err := json.Unmarshal([]byte(`{
      "activePlayer":{"riotId":"Known#NA1"},"gameData":{"gameTime":120},
      "allPlayers":[
        {"riotId":"   ","riotIdGameName":"","summonerName":"","championName":"Sylas","team":"CHAOS","scores":{"creepScore":60}},
        {"riotId":"#NA1","summonerName":"Unknown","championName":"Lillia","team":"ORDER","scores":{"creepScore":100}},
        {"riotId":"Player#EUW","championName":"Ahri","team":"ORDER","scores":{"creepScore":25}}
      ]}`), &raw)
    if err != nil {t.Fatal(err)}
    snap, err := normalizeGame(raw,time.Now())
    if err != nil {t.Fatal(err)}
    if snap.Players[0].Name != "Sylas" || snap.Players[1].Name != "Lillia" { t.Fatalf("hidden IDs should use champion: %+v",snap.Players) }
    if snap.Players[2].Name != "Player#EUW" {t.Fatalf("visible Riot ID must be kept: %s", snap.Players[2].Name)}
    if snap.Players[0].CS != 60 || snap.Players[1].CS != 100 { t.Fatal("CS must stay unchanged") }
}
