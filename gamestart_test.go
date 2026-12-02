package main

import (
	"encoding/json"
	"testing"
)

func rawGame(t *testing.T, js string) map[string]any {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal([]byte(js), &raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestLoadingScreenIsNotAStartedMatch(t *testing.T) {
	cases := []struct {
		name string
		js   string
		want bool
	}{
		{"loading screen: empty event list, clock at 0", `{"gameData":{"gameTime":0},"events":{"Events":[]}}`, false},
		{"loading screen: clock creeping, no GameStart yet", `{"gameData":{"gameTime":14.2},"events":{"Events":[]}}`, false},
		{"match started", `{"gameData":{"gameTime":0.4},"events":{"Events":[{"EventID":0,"EventName":"GameStart","EventTime":0.03}]}}`, true},
		{"mid-game", `{"gameData":{"gameTime":845},"events":{"Events":[{"EventName":"GameStart"},{"EventName":"MinionsSpawning"},{"EventName":"DragonKill"}]}}`, true},
		{"no event list at all, clock running", `{"gameData":{"gameTime":3}}`, true},
		{"no event list at all, clock at 0", `{"gameData":{"gameTime":0}}`, false},
		{"GameStart missed, 2+ minutes in", `{"gameData":{"gameTime":130},"events":{"Events":[{"EventName":"MinionsSpawning"}]}}`, true},
	}
	for _, c := range cases {
		if got := matchHasStarted(rawGame(t, c.js)); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}
