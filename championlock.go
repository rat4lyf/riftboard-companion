package main

import "strings"

// League reports a player's CURRENT form as championName: "Mega Gnar", or whatever
// Neeko is disguised as (another champion, a minion, a ward...). A player's champion
// cannot change during a match, so the companion locks each player slot to the first
// real champion it sees and reports that for the rest of the game (1.5.6+).

// Forms whose name differs from the champion's. Used when the first sighting is
// already transformed (companion started mid-transformation).
var championFormAliases = map[string]string{
	"mega gnar": "Gnar",
}

// Names that are never a champion: Neeko's non-champion disguises and placeholders.
var nonChampionWords = []string{"minion", "ward", "plant", "monster", "scuttle", "krug", "raptor",
	"wolf", "gromp", "sentinel", "brambleback", "herald", "baron", "dragon", "drake", "voidgrub",
	"unknown", "turret", "inhibitor", "nexus", "poro"}

func canonicalChampion(name string) string {
	name = strings.TrimSpace(name)
	if base, ok := championFormAliases[strings.ToLower(name)]; ok {
		return base
	}
	return name
}

func plausibleChampion(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, word := range nonChampionWords {
		if strings.Contains(lower, word) {
			return false
		}
	}
	return true
}

// ChampionLock (1.5.7): League's player list order is NOT stable during a match, so
// nothing here depends on list position (1.5.6 did, and mixed champions up).
//   - A normal champion name is always used exactly as League reports it.
//   - Only a form that is not a champion (Mega Gnar, Neeko as a minion or ward...)
//     is replaced, by the champion last seen for THAT player, matched by Riot ID or,
//     in streamer mode, by team + role + keystone rune. No match: left as reported.
type ChampionLock struct {
	lastTime float64
	known    map[string]string
}

func newChampionLock() *ChampionLock { return &ChampionLock{known: map[string]string{}} }

// Stable identities for one player within a match, best first.
func championIdentities(p Player) []string {
	var keys []string
	if name := strings.TrimSpace(p.Name); strings.Contains(name, "#") && !strings.HasPrefix(name, "#") {
		keys = append(keys, "id|"+strings.ToLower(name))
	}
	if p.Position != "" && p.Position != "UNKNOWN" && strings.TrimSpace(p.Keystone) != "" {
		keys = append(keys, "role|"+p.Team+"|"+p.Position+"|"+strings.ToLower(strings.TrimSpace(p.Keystone)))
	}
	return keys
}

func (l *ChampionLock) Apply(snap *Snapshot) {
	if l.known == nil || snap.GameTime+30 < l.lastTime {
		l.known = map[string]string{} // a new match
	}
	l.lastTime = snap.GameTime
	// A champion appears once per match. A name reported by two players means one of
	// them is disguised (Neeko copying an ally): never learn from those names.
	counts := map[string]int{}
	for _, p := range snap.Players {
		counts[strings.ToLower(canonicalChampion(p.Champion))]++
	}
	for i := range snap.Players {
		p := &snap.Players[i]
		current := strings.TrimSpace(p.Champion)
		champion := canonicalChampion(current)
		keys := championIdentities(*p)
		duplicate := counts[strings.ToLower(champion)] > 1
		if plausibleChampion(champion) && !duplicate {
			for _, key := range keys {
				l.known[key] = champion
			}
		} else {
			// A form, or one of two players reporting the same champion: use what THIS
			// player was last seen as, if that differs (the real owner keeps the name).
			for _, key := range keys {
				if real := l.known[key]; real != "" {
					champion = real
					break
				}
			}
		}
		if champion == current {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(p.Name), current) {
			p.Name = champion // streamer mode shows the form's name as the player's name
		}
		p.Champion = champion
	}
}
