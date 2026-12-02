package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const riotPlayerItemsEndpoint = "https://127.0.0.1:2999/liveclientdata/playeritems"
const riotPlayerListEndpoint = "https://127.0.0.1:2999/liveclientdata/playerlist"

// These are private, per-poll annotations. normalizeGame does not publish them.
const questExplicitClearsKey = "riftboardQuestExplicitClears"
const questCompletionObservedKey = "riftboardBotQuestCompletionObserved"
const questRoleBootClearObservedKey = "riftboardRoleBootClearObserved"

type questSlotClear struct{ Slot, ItemID int }
type questInventoryObservation struct {
	Available bool
	Items     []any
}

// Query the two Riot views independently. Only response-owned result slices are
// written concurrently; every mutation of the game/player maps happens after
// both fetches finish. A slow playeritems request cannot starve playerlist.
func enrichRoleQuestItems(ctx context.Context, client *http.Client, raw map[string]any) {
	enrichRoleQuestItemsFromEndpoints(ctx, client, raw, riotPlayerItemsEndpoint, riotPlayerListEndpoint)
}
func enrichRoleQuestItemsFromEndpoints(ctx context.Context, client *http.Client, raw map[string]any, itemsEndpoint, listEndpoint string) {
	players := list(raw["allPlayers"])
	var targeted, roster []questInventoryObservation
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); targeted = fetchRoleQuestInventories(ctx, client, players, itemsEndpoint) }()
	go func() { defer wg.Done(); roster = fetchSupportInventories(ctx, client, players, listEndpoint) }()
	wg.Wait()
	if errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	for i, entry := range players {
		p := object(entry)
		if roster[i].Available {
			applyQuestInventoryObservation(p, roster[i], false)
		}
		if targeted[i].Available {
			applyQuestInventoryObservation(p, targeted[i], true)
		}
	}
}

func inventoryIdentifiers(p map[string]any) []string {
	candidates := []string{st(p["summonerName"]), st(p["riotId"])}
	gameName, tag := strings.TrimSpace(st(p["riotIdGameName"])), strings.TrimSpace(st(p["riotIdTagLine"]))
	if gameName != "" && tag != "" {
		candidates = append(candidates, gameName+"#"+tag)
	}
	candidates = append(candidates, gameName)
	out := []string{}
	seen := map[string]bool{}
	for _, name := range candidates {
		name = strings.TrimSpace(name)
		if name == "" || seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		out = append(out, name)
	}
	return out
}

// Kept as a targeted-view wrapper for diagnostics and behavioral tests.
func enrichRoleQuestItemsAt(ctx context.Context, client *http.Client, raw map[string]any, endpoint string) {
	players := list(raw["allPlayers"])
	observations := fetchRoleQuestInventories(ctx, client, players, endpoint)
	if errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	for i, entry := range players {
		if observations[i].Available {
			applyQuestInventoryObservation(object(entry), observations[i], true)
		}
	}
}
func fetchRoleQuestInventories(ctx context.Context, client *http.Client, players []any, endpoint string) []questInventoryObservation {
	observations := make([]questInventoryObservation, len(players))
	var wg sync.WaitGroup
	for index, entry := range players {
		p := object(entry)
		role := strings.ToUpper(st(p["position"]))
		if role != "BOTTOM" && role != "UTILITY" {
			continue
		}
		names := inventoryIdentifiers(p)
		if len(names) == 0 {
			continue
		}
		wg.Add(1)
		go func(index int, names []string) {
			defer wg.Done()
			// Leave reconciliation headroom inside the production 1800ms budget.
			requestCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			defer cancel()
			for _, name := range names {
				req, err := http.NewRequestWithContext(requestCtx, "GET", endpoint+"?riotId="+url.QueryEscape(name), nil)
				if err != nil {
					continue
				}
				resp, err := client.Do(req)
				if err != nil {
					continue
				}
				if resp.StatusCode != http.StatusOK {
					_ = resp.Body.Close()
					continue
				}
				var detailed []any
				err = json.NewDecoder(io.LimitReader(resp.Body, 100*1024)).Decode(&detailed)
				_ = resp.Body.Close()
				if err != nil || len(detailed) > 20 {
					continue
				}
				// This is a sparse observation. [] never proves an omitted role slot empty.
				observations[index] = questInventoryObservation{Available: true, Items: detailed}
				return
			}
		}(index, names)
	}
	wg.Wait()
	return observations
}

// Decode only explicit finite integer fields. Missing/null/negative slot data
// must never be coerced into a destructive clear of slot zero.
func questInventoryInteger(value any, max int) (int, bool) {
	var n float64
	switch v := value.(type) {
	case float64:
		n = v
	case int:
		n = float64(v)
	case json.Number:
		var err error
		n, err = v.Float64()
		if err != nil {
			return 0, false
		}
	default:
		return 0, false
	}
	if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > float64(max) || n != math.Trunc(n) {
		return 0, false
	}
	return int(n), true
}
func questInventoryFields(item map[string]any) (id, slot int, valid bool) {
	id, idOK := questInventoryInteger(item["itemID"], 10000000)
	slot, slotOK := questInventoryInteger(item["slot"], 32)
	return id, slot, idOK && slotOK
}
func questInventoryClear(item map[string]any) (questSlotClear, bool) {
	id, slot, valid := questInventoryFields(item)
	if !valid {
		return questSlotClear{}, false
	}
	if id == 0 {
		return questSlotClear{Slot: slot}, true
	}
	if id == 2055 || isQuestBoot(item) {
		if count, ok := questInventoryInteger(item["count"], 1000); ok && count == 0 {
			return questSlotClear{Slot: slot, ItemID: id}, true
		}
	}
	return questSlotClear{}, false
}
func mergeRiotInventorySlots(original, detailed []any) []any {
	result := append([]any(nil), original...)
	for _, raw := range detailed {
		m := object(raw)
		_, slot, valid := questInventoryFields(m)
		if !valid {
			continue
		}
		if clear, empty := questInventoryClear(m); empty {
			kept := result[:0]
			for _, old := range result {
				oldID, oldSlot, oldValid := questInventoryFields(object(old))
				if oldValid && oldSlot == clear.Slot && (clear.ItemID == 0 || clear.ItemID == oldID) {
					continue
				}
				kept = append(kept, old)
			}
			result = kept
			continue
		}
		found := -1
		for i, old := range result {
			_, oldSlot, oldValid := questInventoryFields(object(old))
			if oldValid && oldSlot == slot {
				found = i
				break
			}
		}
		if found >= 0 {
			result[found] = raw
		} else {
			result = append(result, raw)
		}
	}
	return result
}

func applyQuestInventoryObservation(p map[string]any, observation questInventoryObservation, targeted bool) {
	original := list(p["items"])
	initial := original
	incoming := observation.Items
	role := strings.ToUpper(st(p["position"]))
	if targeted && role == "BOTTOM" {
		reportedExtraBoot := false
		for _, raw := range original {
			item := object(raw)
			_, slot, valid := questInventoryFields(item)
			_, empty := questInventoryClear(item)
			if valid && !empty && slot > 6 && isQuestBoot(item) {
				reportedExtraBoot = true
			}
		}
		if reportedExtraBoot || questMarker(original) {
			p[questCompletionObservedKey] = true
		}
		boots := map[[2]int]bool{}
		for _, raw := range incoming {
			item := object(raw)
			id, slot, valid := questInventoryFields(item)
			_, clear := questInventoryClear(item)
			if valid && !clear && slot != 6 && isQuestBoot(item) {
				boots[[2]int{slot, id}] = true
			}
		}
		if len(boots) == 1 {
			// A unique directly reported boot supersedes older boots from the
			// initial aggregate view, including a stale extra-slot item.
			kept := make([]any, 0, len(original))
			for _, raw := range original {
				if !isQuestBoot(object(raw)) {
					kept = append(kept, raw)
				}
			}
			original = kept
		} else if len(boots) > 1 {
			// Contradictory targeted boots cannot establish which one is current.
			kept := make([]any, 0, len(incoming))
			for _, raw := range incoming {
				if !isQuestBoot(object(raw)) {
					kept = append(kept, raw)
				}
			}
			incoming = kept
		}
	}
	clears, _ := p[questExplicitClearsKey].([]questSlotClear)
	for _, raw := range incoming {
		if clear, ok := questInventoryClear(object(raw)); ok {
			clears = append(clears, clear)
			if role == "BOTTOM" {
				for _, old := range initial {
					item := object(old)
					id, slot, valid := questInventoryFields(item)
					if valid && slot > 6 && isQuestBoot(item) && slot == clear.Slot && (clear.ItemID == 0 || clear.ItemID == id) {
						p[questRoleBootClearObservedKey] = true
					}
				}
			}
		}
	}
	if len(clears) > 0 {
		p[questExplicitClearsKey] = clears
	}
	p["items"] = mergeRiotInventorySlots(original, incoming)
}

// /playerlist remains another sparse view of the same Riot inventory. It is
// useful when it actually exposes a ward/clear, not an independent purchase feed.
func enrichSupportFromPlayerList(ctx context.Context, client *http.Client, raw map[string]any, endpoint string) {
	players := list(raw["allPlayers"])
	observations := fetchSupportInventories(ctx, client, players, endpoint)
	if errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	for i, entry := range players {
		if observations[i].Available {
			applyQuestInventoryObservation(object(entry), observations[i], false)
		}
	}
}
func fetchSupportInventories(ctx context.Context, client *http.Client, players []any, endpoint string) []questInventoryObservation {
	observations := make([]questInventoryObservation, len(players))
	reqCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, "GET", endpoint, nil)
	if err != nil {
		return observations
	}
	resp, err := client.Do(req)
	if err != nil {
		return observations
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return observations
	}
	var roster []any
	if json.NewDecoder(io.LimitReader(resp.Body, 768*1024)).Decode(&roster) != nil || len(roster) == 0 || len(roster) > 10 {
		return observations
	}
	for i, entry := range players {
		p := object(entry)
		if strings.ToUpper(st(p["position"])) != "UTILITY" {
			continue
		}
		candidates := []map[string]any{}
		for _, raw := range roster {
			other := object(raw)
			if st(other["team"]) != st(p["team"]) || strings.ToUpper(st(other["position"])) != "UTILITY" {
				continue
			}
			same := false
			for _, field := range []string{"riotId", "summonerName"} {
				a, b := strings.TrimSpace(st(other[field])), strings.TrimSpace(st(p[field]))
				if a != "" && b != "" && strings.EqualFold(a, b) {
					same = true
				}
			}
			if same {
				candidates = append(candidates, other)
			}
		}
		if len(candidates) != 1 {
			continue
		}
		items := []any{}
		for _, raw := range list(candidates[0]["items"]) {
			item := object(raw)
			id, _, valid := questInventoryFields(item)
			if valid && (id == 2055 || id == 0) {
				items = append(items, raw)
			}
		}
		observations[i] = questInventoryObservation{Available: true, Items: items}
	}
	return observations
}
