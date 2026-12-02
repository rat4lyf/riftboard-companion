package main

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

type Item struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
	Slot  int    `json:"slot"`
}
type DragonTake struct {
	Team string `json:"team"`
	Type string `json:"type"`
}

// ObjectiveEvent is an epic-monster kill with Riot's EventTime (game seconds).
// Team is omitted when Riot did not attribute the kill to a known player.
type ObjectiveEvent struct {
	Kind       string  `json:"kind"`
	Time       float64 `json:"time"`
	Team       string  `json:"team,omitempty"`
	DragonType string  `json:"dragonType,omitempty"`
}
type Player struct {
	BotQuestCompleted bool      `json:"botQuestCompleted,omitempty"`
	ID                string    `json:"id"`
	Name              string    `json:"name"`
	Champion          string    `json:"champion"`
	Team              string    `json:"team"`
	Position          string    `json:"position"`
	Level             int       `json:"level"`
	Kills             int       `json:"kills"`
	Deaths            int       `json:"deaths"`
	Assists           int       `json:"assists"`
	CS                int       `json:"cs"`
	Items             []Item    `json:"items"`
	Spells            [2]string `json:"spells"`
	Keystone          string    `json:"keystone"`
	KeystoneID        *int      `json:"keystoneId"`
	Dead              bool      `json:"dead"`
	RespawnTimer      float64   `json:"respawnTimer"`
	Active            bool      `json:"active"`
	// Remembered for the match: Riot removes the pet item at Primal Smite.
	JunglePet string `json:"junglePet,omitempty"`
}
type TeamScore struct {
	Kills   int      `json:"kills"`
	Grubs   int      `json:"grubs"`
	Dragons []string `json:"dragons"`
	Barons  int      `json:"barons"`
	Heralds int      `json:"heralds"`
	Towers  int      `json:"towers"`
}
type Snapshot struct {
	Status        string       `json:"status"`
	GameTime      float64      `json:"gameTime"`
	Mode          string       `json:"mode"`
	Map           string       `json:"map"`
	CapturedAt    int64        `json:"capturedAt"`
	ActivePlayer  string       `json:"activePlayer"`
	Players       []Player     `json:"players"`
	Blue          TeamScore    `json:"blue"`
	Red           TeamScore    `json:"red"`
	DragonHistory []DragonTake `json:"dragonHistory,omitempty"`
	DragonSoul    *string      `json:"dragonSoul,omitempty"`
	// Epic-monster kill times for the overlay's spawn timers.
	ObjectiveEvents []ObjectiveEvent `json:"objectiveEvents,omitempty"`
	// League platform (e.g. EUW1) used only to build public OP.GG links.
	Platform string `json:"platform,omitempty"`
}

func object(x any) map[string]any {
	v, ok := x.(map[string]any)
	if !ok {
		return map[string]any{}
	}
	return v
}
func list(x any) []any {
	v, ok := x.([]any)
	if !ok {
		return []any{}
	}
	return v
}
func st(x any) string {
	v, ok := x.(string)
	if !ok {
		return ""
	}
	return v
}
func nn(x any) int {
	v, ok := x.(float64)
	if !ok || v < 0 || v > 1e7 {
		return 0
	}
	return int(v)
}
func numb(x any) float64 {
	v, ok := x.(float64)
	if !ok || v < 0 || v > 1e7 {
		return 0
	}
	return v
}
func boolean(x any) bool { b, ok := x.(bool); return ok && b }
func first(values ...string) string {
	for _, s := range values {
		if s != "" {
			return s
		}
	}
	return ""
}

// Streamer mode can hide the player's Riot ID and legacy summoner name.
// Use the champion as the displayed name when no usable player name exists.
// Keep the original Riot IDs separate for event attribution and active-player checks.
func getName(p map[string]any) string {
	// Prefer a full Riot ID. Some clients (e.g. with "Hide Other Player's Names" on but
	// streamer mode off) send riotId without its #TAG while riotIdGameName and
	// riotIdTagLine are both present: rebuild "Name#TAG" so OP.GG links still work.
	riotID := strings.TrimSpace(st(p["riotId"]))
	if strings.Contains(riotID, "#") && !strings.HasPrefix(riotID, "#") && !strings.HasSuffix(riotID, "#") {
		return riotID
	}
	gameName, tagLine := strings.TrimSpace(st(p["riotIdGameName"])), strings.TrimPrefix(strings.TrimSpace(st(p["riotIdTagLine"])), "#")
	if gameName == "" && riotID != "" && !strings.Contains(riotID, "#") {
		gameName = riotID
	}
	if gameName != "" && tagLine != "" && !strings.EqualFold(gameName, "unknown") {
		return gameName + "#" + tagLine
	}
	for _, candidate := range []string{st(p["riotId"]), st(p["riotIdGameName"]), st(p["summonerName"])} {
		candidate = strings.TrimSpace(candidate)
		if candidate != "" && !strings.EqualFold(candidate, "unknown") && !strings.HasPrefix(candidate, "#") {
			return candidate
		}
	}
	return first(strings.TrimSpace(st(p["championName"])), strings.TrimSpace(strings.TrimPrefix(st(p["rawChampionName"]), "game_character_displayname_")), "Unknown Champion")
}
func playerIsActive(p, active map[string]any) bool {
	target := strings.ToLower(getName(p))
	withoutTag := strings.SplitN(target, "#", 2)[0]
	for _, s := range []string{st(active["riotId"]), st(active["riotIdGameName"]), st(active["summonerName"])} {
		if s != "" && (strings.ToLower(s) == target || strings.ToLower(s) == withoutTag) {
			return true
		}
	}
	return false
}
func normTeam(v string) string {
	if strings.ToUpper(v) == "CHAOS" {
		return "RED"
	}
	return "BLUE"
}
func normPosition(v string) string {
	v = strings.ToUpper(v)
	switch v {
	case "TOP", "JUNGLE", "MIDDLE", "BOTTOM", "UTILITY":
		return v
	}
	return "UNKNOWN"
}
func normDragon(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "air", "cloud":
		return "Cloud"
	case "fire", "infernal":
		return "Infernal"
	case "earth", "mountain":
		return "Mountain"
	case "water", "ocean":
		return "Ocean"
	case "hextech":
		return "Hextech"
	case "chemtech", "chemical":
		return "Chemtech"
	case "elder":
		return "Elder"
	}
	if v == "" {
		return "Unknown"
	}
	return "Unknown"
}
func inferSoul(history []DragonTake) *string {
	// Only report a secured soul after a team has killed FOUR elemental drakes.
	// The third elemental dragon overall defines the map soul type.
	elemental := make([]DragonTake, 0, len(history))
	counts := map[string]int{"BLUE": 0, "RED": 0}
	for _, h := range history {
		if h.Type == "Elder" {
			continue
		}
		elemental = append(elemental, h)
		counts[h.Team]++
		if counts[h.Team] == 4 {
			soulType := h.Type
			if len(elemental) >= 3 && elemental[2].Type != "Unknown" {
				soulType = elemental[2].Type
			}
			if soulType == "Unknown" {
				return nil
			}
			return &soulType
		}
	}
	return nil
}
func newScore() TeamScore { return TeamScore{Dragons: []string{}} }
func normalizeGame(raw map[string]any, when time.Time) (Snapshot, error) {
	game := object(raw["gameData"])
	active := object(raw["activePlayer"])
	all := list(raw["allPlayers"])
	if len(all) < 2 || len(all) > 10 {
		return Snapshot{}, fmt.Errorf("game roster not ready (%d players)", len(all))
	}
	sn := Snapshot{Status: "live", GameTime: numb(game["gameTime"]), Mode: first(st(game["gameMode"]), "CLASSIC"), Map: first(st(game["mapName"]), "Summoner's Rift"), CapturedAt: when.UnixMilli(), ActivePlayer: first(st(active["riotId"]), st(active["summonerName"])), Players: make([]Player, 0, len(all)), Blue: newScore(), Red: newScore(), DragonHistory: make([]DragonTake, 0, 8)}
	teamByName := make(map[string]string)
	addAlias := func(alias, team string) {
		key := strings.ToLower(strings.TrimSpace(alias))
		if key == "" {
			return
		}
		if prev, exists := teamByName[key]; exists && prev != team {
			teamByName[key] = ""
		} else if !exists {
			teamByName[key] = team
		}
	}
	for i, r := range all {
		p := object(r)
		scores := object(p["scores"])
		spells := object(p["summonerSpells"])
		runes := object(p["runes"])
		key := object(runes["keystone"])
		name := getName(p)
		champion := first(strings.TrimSpace(st(p["championName"])), strings.TrimSpace(strings.TrimPrefix(st(p["rawChampionName"]), "game_character_displayname_")), "Unknown Champion")
		pl := Player{ID: fmt.Sprintf("%s:%d", name, i), Name: name, Champion: champion, Team: normTeam(st(p["team"])), Position: normPosition(st(p["position"])), Level: nn(p["level"]), Kills: nn(scores["kills"]), Deaths: nn(scores["deaths"]), Assists: nn(scores["assists"]), CS: nn(scores["creepScore"]), Items: []Item{}, Spells: [2]string{st(object(spells["summonerSpellOne"])["displayName"]), st(object(spells["summonerSpellTwo"])["displayName"])}, Keystone: st(key["displayName"]), Dead: boolean(p["isDead"]), RespawnTimer: numb(p["respawnTimer"]), Active: playerIsActive(p, active)}
		pl.BotQuestCompleted = pl.Position == "BOTTOM" && boolean(p[questBotCompletedKey])
		if pl.Level < 1 {
			pl.Level = 1
		}
		if pl.Level > 30 {
			pl.Level = 30
		}
		if v, ok := key["id"].(float64); ok && v == float64(int(v)) {
			val := int(v)
			pl.KeystoneID = &val
		}
		for _, ri := range list(p["items"]) {
			o := object(ri)
			id := nn(o["itemID"])
			if id == 0 {
				continue
			}
			pl.Items = append(pl.Items, Item{ID: id, Name: st(o["displayName"]), Count: nn(o["count"]), Slot: nn(o["slot"])})
		}
		for i := 0; i < len(pl.Items); i++ {
			for j := i + 1; j < len(pl.Items); j++ {
				if pl.Items[j].Slot < pl.Items[i].Slot {
					pl.Items[i], pl.Items[j] = pl.Items[j], pl.Items[i]
				}
			}
		}
		// Preserve Riot's additional role-quest slot (e.g. bot boots at slot 7+).
		// Seven entries were previously kept, silently discarding this item.
		// Bound the upload to a small, defensive maximum without losing real slots.
		if len(pl.Items) > 16 {
			pl.Items = pl.Items[:16]
		}
		sn.Players = append(sn.Players, pl)
		if pl.Team == "BLUE" {
			sn.Blue.Kills += pl.Kills
		} else {
			sn.Red.Kills += pl.Kills
		}
		for _, alias := range []string{st(p["riotId"]), st(p["riotIdGameName"]), st(p["summonerName"])} {
			addAlias(alias, pl.Team)
			addAlias(strings.SplitN(alias, "#", 2)[0], pl.Team)
		}
	}
	for _, e := range list(object(raw["events"])["Events"]) {
		event := object(e)
		eventName := st(event["EventName"])
		team := teamByName[strings.ToLower(strings.TrimSpace(st(event["KillerName"])))]
		if team == "" {
			assisters := list(event["Assisters"])
			if len(assisters) > 0 {
				candidate := ""
				valid := true
				for _, v := range assisters {
					t := teamByName[strings.ToLower(strings.TrimSpace(st(v)))]
					if t == "" || (candidate != "" && candidate != t) {
						valid = false
						break
					}
					candidate = t
				}
				if valid {
					team = candidate
				}
			}
		}
		if team == "" && (eventName == "TurretKilled" || eventName == "InhibKilled") {
			destroyed := first(st(event["TurretKilled"]), st(event["InhibKilled"]))
			if strings.Contains(destroyed, "TOrder") {
				team = "RED"
			} else if strings.Contains(destroyed, "TChaos") {
				team = "BLUE"
			}
		}
		// Spawn timers need the kill time even when the killer is not attributed.
		eventTime := numb(event["EventTime"])
		switch eventName {
		case "HordeKill":
			sn.ObjectiveEvents = append(sn.ObjectiveEvents, ObjectiveEvent{Kind: "grub", Time: eventTime, Team: team})
		case "HeraldKill":
			sn.ObjectiveEvents = append(sn.ObjectiveEvents, ObjectiveEvent{Kind: "herald", Time: eventTime, Team: team})
		case "BaronKill":
			sn.ObjectiveEvents = append(sn.ObjectiveEvents, ObjectiveEvent{Kind: "baron", Time: eventTime, Team: team})
		case "DragonKill":
			dType := normDragon(st(event["DragonType"]))
			kind := "dragon"
			if dType == "Elder" {
				kind = "elder"
			}
			sn.ObjectiveEvents = append(sn.ObjectiveEvents, ObjectiveEvent{Kind: kind, Time: eventTime, Team: team, DragonType: dType})
		}
		if len(sn.ObjectiveEvents) > 128 {
			sn.ObjectiveEvents = sn.ObjectiveEvents[len(sn.ObjectiveEvents)-128:]
		}
		if team == "" {
			continue
		}
		scores := &sn.Blue
		if team == "RED" {
			scores = &sn.Red
		}
		switch eventName {
		case "HordeKill":
			scores.Grubs++
		case "DragonKill":
			dType := normDragon(st(event["DragonType"]))
			scores.Dragons = append(scores.Dragons, dType)
			sn.DragonHistory = append(sn.DragonHistory, DragonTake{Team: team, Type: dType})
		case "BaronKill":
			scores.Barons++
		case "HeraldKill":
			scores.Heralds++
		case "TurretKilled":
			scores.Towers++
		}
	}
	sn.DragonSoul = inferSoul(sn.DragonHistory)
	if sn.Players == nil {
		return sn, errors.New("roster is missing")
	}
	return sn, nil
}
