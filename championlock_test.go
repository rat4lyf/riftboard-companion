package main

import "testing"

type lp struct{ name, champ, team, pos, keystone string }

func lockSnapOf(t float64, ps ...lp) Snapshot {
	s := Snapshot{GameTime: t}
	for _, p := range ps {
		s.Players = append(s.Players, Player{Name: p.name, Champion: p.champ, Team: p.team, Position: p.pos, Keystone: p.keystone})
	}
	return s
}

func champsOf(s Snapshot) map[string]string {
	out := map[string]string{}
	for _, p := range s.Players {
		out[p.Team+"/"+p.Position] = p.Champion
	}
	return out
}

// The 1.5.6 bug: League reorders its player list; champions must follow the players.
func TestChampionsNeverSwapWhenLeagueReordersPlayers(t *testing.T) {
	l := newChampionLock()
	gwen := lp{"Gwens Sock#NA1", "Gwen", "BLUE", "MIDDLE", "Phase Rush"}
	darius := lp{"Darius", "Darius", "BLUE", "TOP", "Conqueror"} // streamer mode
	naafiri := lp{"Naafiri", "Naafiri", "BLUE", "JUNGLE", "Dark Harvest"}
	s := lockSnapOf(5, naafiri, gwen, darius) // loading-screen order
	l.Apply(&s)
	s = lockSnapOf(60, darius, naafiri, gwen) // reordered later
	l.Apply(&s)
	want := map[string]string{"BLUE/TOP": "Darius", "BLUE/JUNGLE": "Naafiri", "BLUE/MIDDLE": "Gwen"}
	for k, v := range want {
		if champsOf(s)[k] != v {
			t.Fatalf("%s: got %q want %q (all %v)", k, champsOf(s)[k], v, champsOf(s))
		}
	}
	if s.Players[0].Name != "Darius" || s.Players[2].Name != "Gwens Sock#NA1" {
		t.Fatalf("names changed: %+v", s.Players)
	}
}

func TestFormsResolveToTheSamePlayersChampion(t *testing.T) {
	l := newChampionLock()
	s := lockSnapOf(60,
		lp{"Gnar", "Gnar", "RED", "TOP", "Grasp of the Undying"},
		lp{"Neeko", "Neeko", "RED", "MIDDLE", "Electrocute"},
		lp{"Me#NA1", "Gwen", "BLUE", "TOP", "Conqueror"})
	l.Apply(&s)
	// Reordered AND transformed (streamer mode: names follow the form).
	s = lockSnapOf(600,
		lp{"Caster Minion", "Caster Minion", "RED", "MIDDLE", "Electrocute"},
		lp{"Me#NA1", "Gwen", "BLUE", "TOP", "Conqueror"},
		lp{"Mega Gnar", "Mega Gnar", "RED", "TOP", "Grasp of the Undying"})
	l.Apply(&s)
	got := champsOf(s)
	if got["RED/MIDDLE"] != "Neeko" || got["RED/TOP"] != "Gnar" || got["BLUE/TOP"] != "Gwen" {
		t.Fatalf("forms resolved wrongly: %v", got)
	}
	if s.Players[0].Name != "Neeko" || s.Players[2].Name != "Gnar" {
		t.Fatalf("streamer-mode names should follow: %+v", s.Players)
	}
}

func TestFormsWithRiotIDsAndMidTransformStart(t *testing.T) {
	l := newChampionLock()
	// Companion starts while Gnar is Mega and Neeko is a minion: alias works, minion stays as reported.
	s := lockSnapOf(900, lp{"Big#EUW", "Mega Gnar", "RED", "UNKNOWN", ""}, lp{"Sneaky#EUW", "Melee Minion", "RED", "UNKNOWN", ""})
	l.Apply(&s)
	if s.Players[0].Champion != "Gnar" || s.Players[1].Champion != "Melee Minion" {
		t.Fatalf("got %+v", s.Players)
	}
	s = lockSnapOf(905, lp{"Sneaky#EUW", "Neeko", "RED", "UNKNOWN", ""}, lp{"Big#EUW", "Gnar", "RED", "UNKNOWN", ""})
	l.Apply(&s)
	s = lockSnapOf(910, lp{"Big#EUW", "Gnar", "RED", "UNKNOWN", ""}, lp{"Sneaky#EUW", "Siege Minion", "RED", "UNKNOWN", ""})
	l.Apply(&s)
	if s.Players[1].Champion != "Neeko" {
		t.Fatalf("Neeko by Riot ID: %+v", s.Players[1])
	}
}

func TestUnknownFormWithoutIdentityIsLeftAlone(t *testing.T) {
	l := newChampionLock()
	s := lockSnapOf(60, lp{"Neeko", "Neeko", "RED", "UNKNOWN", ""}, lp{"Zed", "Zed", "RED", "UNKNOWN", ""})
	l.Apply(&s)
	s = lockSnapOf(70, lp{"Zed", "Zed", "RED", "UNKNOWN", ""}, lp{"Caster Minion", "Caster Minion", "RED", "UNKNOWN", ""})
	l.Apply(&s)
	if s.Players[0].Champion != "Zed" || s.Players[1].Champion != "Caster Minion" {
		t.Fatalf("must not guess without a stable identity: %+v", s.Players)
	}
}

func TestChampionMemoryResetsForANewGame(t *testing.T) {
	l := newChampionLock()
	s := lockSnapOf(800, lp{"A#NA1", "Neeko", "RED", "MIDDLE", "Electrocute"})
	l.Apply(&s)
	s = lockSnapOf(20, lp{"A#NA1", "Caster Minion", "RED", "MIDDLE", "Electrocute"})
	l.Apply(&s)
	if s.Players[0].Champion != "Caster Minion" {
		t.Fatalf("previous match leaked: %q", s.Players[0].Champion)
	}
}

func TestNeekoCopyingAnAllyIsResolvedFromTheDuplicate(t *testing.T) {
	l := newChampionLock()
	s := lockSnapOf(60,
		lp{"Neeko", "Neeko", "RED", "MIDDLE", "Electrocute"},
		lp{"Thresh", "Thresh", "RED", "UTILITY", "Aftershock"},
		lp{"Me#NA1", "Gwen", "BLUE", "TOP", "Conqueror"})
	l.Apply(&s)
	// Neeko disguised as her ally Thresh; list also reordered.
	s = lockSnapOf(700,
		lp{"Thresh", "Thresh", "RED", "UTILITY", "Aftershock"},
		lp{"Me#NA1", "Gwen", "BLUE", "TOP", "Conqueror"},
		lp{"Thresh", "Thresh", "RED", "MIDDLE", "Electrocute"})
	l.Apply(&s)
	got := champsOf(s)
	if got["RED/MIDDLE"] != "Neeko" || got["RED/UTILITY"] != "Thresh" || s.Players[2].Name != "Neeko" {
		t.Fatalf("duplicate not resolved: %v %+v", got, s.Players)
	}
	// Disguise drops: back to normal, and Neeko's memory was not overwritten with Thresh.
	s = lockSnapOf(720, lp{"Neeko", "Neeko", "RED", "MIDDLE", "Electrocute"}, lp{"Thresh", "Thresh", "RED", "UTILITY", "Aftershock"})
	l.Apply(&s)
	s = lockSnapOf(730, lp{"Caster Minion", "Caster Minion", "RED", "MIDDLE", "Electrocute"}, lp{"Thresh", "Thresh", "RED", "UTILITY", "Aftershock"})
	l.Apply(&s)
	if s.Players[0].Champion != "Neeko" {
		t.Fatalf("Neeko memory corrupted: %+v", s.Players[0])
	}
}
