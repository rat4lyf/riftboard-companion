package main

// League's live-game API (port 2999) already answers during the loading screen, so
// the scoreboard used to appear before the match began. League fires a "GameStart"
// event the moment the match actually starts (the in-game timer starts counting), so
// the companion waits for it before publishing a scoreboard (1.5.8+).
func matchHasStarted(raw map[string]any) bool {
	events, hasEvents := object(raw["events"])["Events"]
	if hasEvents && events != nil {
		for _, e := range list(events) {
			if st(object(e)["EventName"]) == "GameStart" {
				return true
			}
		}
	}
	gameTime := numb(object(raw["gameData"])["gameTime"])
	if !hasEvents || events == nil {
		// No event list at all (unusual modes): fall back to the clock running.
		return gameTime > 1
	}
	// Safety net if GameStart was somehow missed: no loading screen lasts 2 minutes
	// of game time.
	return gameTime >= 120
}
