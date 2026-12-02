package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func petSnap(t float64, jungleItems []Item) Snapshot {
	return Snapshot{GameTime: t, Players: []Player{
		{ID: "a:0", Name: "Jungler#NA1", Champion: "Lillia", Team: "blue", Items: jungleItems},
		{ID: "b:1", Name: "Enemy#EUW", Champion: "Kayn", Team: "red", Items: []Item{{ID: 1105, Name: "Mosstomper Seedling"}}},
	}}
}

func TestJunglePetRememberedAfterPrimalRemovesThePetItem(t *testing.T) {
	tr := newJunglePetTracker()
	s := petSnap(300, []Item{{ID: 1106, Name: "Gustwalker Hatchling"}, {ID: 1055}})
	tr.Apply(&s)
	if s.Players[0].JunglePet != "gustwalker" || s.Players[1].JunglePet != "mosstomper" {
		t.Fatalf("pets not detected: %+v", s.Players)
	}
	// Primal Smite: Riot removed the pet item.
	s = petSnap(1100, []Item{{ID: 1055}, {ID: 3115}})
	s.Players[1].Items = nil
	tr.Apply(&s)
	if s.Players[0].JunglePet != "gustwalker" || s.Players[1].JunglePet != "mosstomper" {
		t.Fatalf("pets forgotten after the item disappeared: %+v", s.Players)
	}
	b, _ := json.Marshal(s.Players[0])
	if !strings.Contains(string(b), `"junglePet":"gustwalker"`) {
		t.Fatalf("junglePet missing from JSON: %s", b)
	}
}

func TestJunglePetAllKnownIDsAndNames(t *testing.T) {
	cases := map[int]string{1101: "scorchclaw", 1107: "scorchclaw", 1211: "scorchclaw", 1102: "gustwalker", 1106: "gustwalker", 1210: "gustwalker", 1103: "mosstomper", 1105: "mosstomper", 1209: "mosstomper"}
	for id, want := range cases {
		if got := junglePetFromItems([]Item{{ID: 3340}, {ID: id}}); got != want {
			t.Errorf("%d: got %q want %q", id, got, want)
		}
	}
	if got := junglePetFromItems([]Item{{ID: 9999, Name: "Scorchclaw Pup"}}); got != "scorchclaw" {
		t.Errorf("name fallback: %q", got)
	}
	if got := junglePetFromItems([]Item{{ID: 1001, Name: "Boots"}}); got != "" {
		t.Errorf("non-pet: %q", got)
	}
}

func TestJunglePetSurvivesStreamerModeToggle(t *testing.T) {
	tr := newJunglePetTracker()
	s := petSnap(400, []Item{{ID: 1107}})
	tr.Apply(&s)
	s = petSnap(1300, nil)
	s.Players[1].Name = "Kayn" // streamer mode turned on: other names become champions
	tr.Apply(&s)
	if s.Players[0].JunglePet != "scorchclaw" || s.Players[1].JunglePet != "mosstomper" {
		t.Fatalf("pets lost on streamer-mode toggle: %+v", s.Players)
	}
}

func TestJunglePetMemoryResetsForANewGame(t *testing.T) {
	tr := newJunglePetTracker()
	s := petSnap(600, []Item{{ID: 1107}})
	tr.Apply(&s)
	// Same players, clock back at the start: a new game (e.g. Practice Tool restart).
	s = petSnap(20, nil)
	s.Players[1].Items = nil
	tr.Apply(&s)
	if s.Players[0].JunglePet != "" || s.Players[1].JunglePet != "" {
		t.Fatalf("old game's pets leaked: %+v", s.Players)
	}
	// 1.5.7: the list order changing mid-match must not move a pet to another player.
	s = petSnap(700, []Item{{ID: 1101}})
	tr.Apply(&s)
	s.Players[0], s.Players[1] = s.Players[1], s.Players[0]
	s.Players[0].Items, s.Players[1].Items = nil, nil
	tr.Apply(&s)
	if s.Players[1].Name != "Jungler#NA1" || s.Players[1].JunglePet != "scorchclaw" || s.Players[0].JunglePet != "mosstomper" {
		t.Fatalf("pets followed list positions instead of players: %+v", s.Players)
	}
}
