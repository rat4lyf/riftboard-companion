package main

import "strings"

// Riot removes the jungle pet item from the inventory once Smite upgrades to Primal
// Smite, so nothing in a later snapshot says which pet (and therefore which Primal
// Smite icon) a jungler has. The companion sees the whole match, so it remembers
// each player's pet and sends it as Player.JunglePet for the rest of the game.

var junglePetItemIDs = map[int]string{
	1101: "scorchclaw", 1107: "scorchclaw", 1211: "scorchclaw",
	1102: "gustwalker", 1106: "gustwalker", 1210: "gustwalker",
	1103: "mosstomper", 1105: "mosstomper", 1209: "mosstomper",
}

func junglePetFromItems(items []Item) string {
	for _, item := range items {
		if pet := junglePetItemIDs[item.ID]; pet != "" {
			return pet
		}
	}
	for _, item := range items {
		name := strings.ToLower(item.Name)
		for _, pet := range []string{"scorchclaw", "gustwalker", "mosstomper"} {
			if strings.Contains(name, pet) {
				return pet
			}
		}
	}
	return ""
}

// JunglePetTracker (1.5.7): keyed by stable player identities (Riot ID, or team +
// role + keystone), never by list position or by the champion name, which changes
// with forms like Mega Gnar and Neeko's disguises.
type JunglePetTracker struct {
	lastTime float64
	pets     map[string]string
}

func newJunglePetTracker() *JunglePetTracker { return &JunglePetTracker{pets: map[string]string{}} }

func junglePetIdentities(p Player) []string {
	keys := championIdentities(p)
	// Last resort (e.g. no role yet): team + champion.
	return append(keys, "champ|"+p.Team+"|"+strings.ToLower(p.Champion))
}

// Apply records pets seen in this snapshot and fills JunglePet for every player
// whose pet is known this match. The clock jumping back means a new match.
func (t *JunglePetTracker) Apply(snap *Snapshot) {
	if t.pets == nil || snap.GameTime+30 < t.lastTime {
		t.pets = map[string]string{}
	}
	t.lastTime = snap.GameTime
	for i := range snap.Players {
		keys := junglePetIdentities(snap.Players[i])
		if pet := junglePetFromItems(snap.Players[i].Items); pet != "" {
			for _, key := range keys {
				t.pets[key] = pet
			}
		}
		snap.Players[i].JunglePet = ""
		for _, key := range keys {
			if pet := t.pets[key]; pet != "" {
				snap.Players[i].JunglePet = pet
				break
			}
		}
	}
}
