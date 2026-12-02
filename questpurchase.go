package main

// v1.4.15 portable implementation of the LOCAL test kit's observed ADC boot
// inventory history. Riot sometimes omits the role-slot item; all inferred
// quest transfers are tentative and never used to invent a never-seen item.

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Local annotation: completion survives missing boots and is published separately.
const questBotCompletedKey = "riftboardBotQuestCompleted"

var questBootIDs = map[int]bool{1001: true, 2422: true, 3006: true, 3009: true, 3010: true, 3020: true, 3047: true, 3111: true, 3117: true, 3158: true, 3170: true, 3171: true, 3172: true, 3173: true, 3174: true, 3175: true, 3176: true, 3177: true, 3178: true}
var questBootNames = regexp.MustCompile(`(?i)\bboots?\b|greaves|treads|steelcaps|shoes|soles|crushers|swiftmarch|lucidity|armored advance|spellslinger's|synchronized souls`)

type ObservedBoot struct {
	ItemID      int    `json:"itemID"`
	DisplayName string `json:"displayName"`
	Count       int    `json:"count"`
}
type BootObservation struct {
	At     int    `json:"at"`
	ItemID int    `json:"itemID"`
	Source string `json:"source"`
}
type QuestPurchaseRecord struct {
	Completed            bool          `json:"completed"`
	Evidence             string        `json:"evidence"`
	LatestBoot           *ObservedBoot `json:"latestBoot"`
	RecentNormal         bool          `json:"recentNormal"`
	MissingPolls         int           `json:"missingPolls"`
	LastObservedBootTime float64       `json:"lastObservedBootTime"`
	// Only a directly reported extra slot can authorize a later explicit clear.
	// An inferred transfer does not prove which omitted slot Riot is using.
	LastObservedRoleBootSlot *int              `json:"lastObservedRoleBootSlot,omitempty"`
	Observations             []BootObservation `json:"observations"`
	LatestWardCount          int               `json:"latestWardCount"`
}
type QuestPurchaseHistory struct {
	Version       int                             `json:"version"`
	Roster        string                          `json:"roster"`
	GameID        string                          `json:"gameId"`
	StartEstimate float64                         `json:"startEstimate"`
	Records       map[string]*QuestPurchaseRecord `json:"records"`
}
type QuestPurchaseTracker struct {
	history  QuestPurchaseHistory
	restored *QuestPurchaseHistory
	file     string
}

func newQuestPurchaseTracker() *QuestPurchaseTracker {
	dir, e := dataDir()
	t := &QuestPurchaseTracker{file: filepath.Join(dir, "quest-purchase-history.json")}
	if e == nil {
		if b, e := os.ReadFile(t.file); e == nil {
			var h QuestPurchaseHistory
			if json.Unmarshal(b, &h) == nil && h.Version == 2 && len(h.Roster) > 0 && h.Records != nil {
				t.restored = &h
			}
		}
	}
	return t
}
func (t *QuestPurchaseTracker) save() {
	if t.file == "" || t.history.Version != 2 {
		return
	}
	b, e := json.MarshalIndent(t.history, "", "  ")
	if e != nil {
		return
	}
	tmp := t.file + ".tmp"
	if os.WriteFile(tmp, b, 0600) == nil {
		if os.Rename(tmp, t.file) != nil {
			_ = os.Remove(t.file)
			_ = os.Rename(tmp, t.file)
		}
	}
}
func questGameID(game map[string]any) string {
	v := object(game["gameData"])["gameId"]
	switch n := v.(type) {
	case float64:
		if n > 0 {
			return strconv.FormatInt(int64(n), 10)
		}
	case string:
		return n
	}
	return ""
}
func questRoster(game map[string]any) string {
	keys := []string{}
	for _, raw := range list(game["allPlayers"]) {
		p := object(raw)
		keys = append(keys, st(p["team"])+"/"+st(p["position"])+"/"+first(st(p["championName"]), st(p["rawChampionName"])))
	}
	sort.Strings(keys)
	return strings.Join(keys, "|")
}
func questRoleKey(p map[string]any) string {
	role := strings.ToUpper(st(p["position"]))
	if role != "BOTTOM" && role != "UTILITY" {
		return ""
	}
	side := strings.ToUpper(st(p["team"]))
	if side == "ORDER" {
		return "BLUE:" + role
	}
	if side == "CHAOS" {
		return "RED:" + role
	}
	return ""
}
func isQuestBoot(item map[string]any) bool {
	return nn(item["itemID"]) > 0 && (questBootIDs[nn(item["itemID"])] || questBootNames.MatchString(st(item["displayName"])))
}
func questRegularBoot(items []any) map[string]any {
	for _, raw := range items {
		it := object(raw)
		if isQuestBoot(it) && nn(it["slot"]) <= 5 {
			return it
		}
	}
	return nil
}
func questExtraBoot(items []any) map[string]any {
	for _, raw := range items {
		it := object(raw)
		if isQuestBoot(it) && nn(it["slot"]) > 6 {
			return it
		}
	}
	return nil
}
func questMarker(items []any) bool {
	for _, raw := range items {
		if nn(object(raw)["itemID"]) == 1207 {
			return true
		}
	}
	return false
}
func questBoot(item map[string]any) *ObservedBoot {
	name := st(item["displayName"])
	if name == "" {
		name = "Boots #" + strconv.Itoa(nn(item["itemID"]))
	}
	return &ObservedBoot{ItemID: nn(item["itemID"]), DisplayName: name, Count: 1}
}
func (t *QuestPurchaseTracker) begin(game map[string]any, now time.Time) bool {
	secs := numb(object(game["gameData"])["gameTime"])
	if len(list(game["allPlayers"])) < 2 {
		return false
	}
	roster := questRoster(game)
	id := questGameID(game)
	start := float64(now.UnixMilli()) - secs*1000
	old := &t.history
	if old.Version != 2 {
		old = t.restored
	}
	same := old != nil && old.Roster == roster && math.Abs(start-old.StartEstimate) < 90000 && (old.GameID == "" || id == "" || old.GameID == id)
	if !same {
		t.history = QuestPurchaseHistory{Version: 2, Roster: roster, GameID: id, StartEstimate: start, Records: map[string]*QuestPurchaseRecord{}}
		t.restored = nil
		t.save()
	}
	if same && t.history.Version != 2 {
		t.history = *old
		t.restored = nil
	}
	return true
}
func (t *QuestPurchaseTracker) Observe(game map[string]any, now time.Time) {
	if !t.begin(game, now) {
		return
	}
	secs := numb(object(game["gameData"])["gameTime"])
	changed := false
	for _, raw := range list(game["allPlayers"]) {
		p := object(raw)
		key := questRoleKey(p)
		if key == "" {
			continue
		}
		r := t.history.Records[key]
		if r == nil {
			r = &QuestPurchaseRecord{Observations: []BootObservation{}}
			changed = true
		}
		items := list(p["items"])
		// The aggregate endpoint can itself explicitly empty a known slot even
		// when enrichment fails. Record only explicit fields, not sparse absence,
		// and remove zero-count boots before they can be mistaken for ownership.
		clears, _ := p[questExplicitClearsKey].([]questSlotClear)
		hasRawClear := false
		for _, rawItem := range items {
			if clear, ok := questInventoryClear(object(rawItem)); ok {
				clears = append(clears, clear)
				hasRawClear = true
			}
		}
		if hasRawClear {
			p[questExplicitClearsKey] = clears
			items = mergeRiotInventorySlots(items, items)
			p["items"] = items
		}
		if strings.HasSuffix(key, ":BOTTOM") {
			extra, normal := questExtraBoot(items), questRegularBoot(items)
			found := extra
			if found == nil {
				found = normal
			}
			if found == nil && r.LatestBoot != nil {
				explicitlyEmpty := boolean(p[questRoleBootClearObservedKey])
				if r.LastObservedRoleBootSlot != nil {
					clears, _ := p[questExplicitClearsKey].([]questSlotClear)
					for _, clear := range clears {
						if clear.Slot == *r.LastObservedRoleBootSlot && (clear.ItemID == 0 || clear.ItemID == r.LatestBoot.ItemID) {
							explicitlyEmpty = true
						}
					}
				}
				if explicitlyEmpty {
					// Do not recreate a boot whose known extra slot was explicitly
					// cleared. Sparse omissions and normal-slot transfers stay unknown.
					r.LatestBoot = nil
					r.LastObservedRoleBootSlot = nil
					r.RecentNormal = false
					r.MissingPolls = 0
					changed = true
				}
			}
			if found != nil {
				b := questBoot(found)
				if r.LatestBoot == nil || r.LatestBoot.ItemID != b.ItemID {
					r.LastObservedRoleBootSlot = nil
					src := "normal_inventory"
					if extra != nil {
						src = "real_role_slot"
					}
					r.Observations = append(r.Observations, BootObservation{At: int(secs), ItemID: b.ItemID, Source: src})
					if len(r.Observations) > 30 {
						r.Observations = r.Observations[len(r.Observations)-30:]
					}
					changed = true
				}
				r.LatestBoot = b
				if extra != nil {
					slot := nn(extra["slot"])
					if r.LastObservedRoleBootSlot == nil || *r.LastObservedRoleBootSlot != slot {
						r.LastObservedRoleBootSlot = &slot
						changed = true
					}
				}
				if normal != nil {
					r.LastObservedBootTime = secs
				}
			}
			if extra != nil || questMarker(items) || boolean(p[questCompletionObservedKey]) {
				if !r.Completed || r.Evidence != "reported_by_riot" {
					changed = true
				}
				r.Completed = true
				r.Evidence = "reported_by_riot"
				r.MissingPolls = 0
			} else if normal != nil {
				if !r.Completed {
					r.Evidence = "boots_in_normal_inventory"
				}
				if !r.RecentNormal || r.MissingPolls > 0 {
					changed = true
				}
				r.RecentNormal = true
				r.MissingPolls = 0
			} else if r.RecentNormal && r.LatestBoot != nil {
				r.RecentNormal = false
				r.MissingPolls = 1
				changed = true
			} else if !r.Completed && r.MissingPolls > 0 {
				r.MissingPolls++
				changed = true
				if r.MissingPolls >= 3 && secs >= 360 {
					r.Completed = true
					r.Evidence = "inferred_boots_left_normal_inventory"
					r.MissingPolls = 0
				} else if r.MissingPolls >= 6 {
					r.MissingPolls = 0
				}
			}
		} else {
			count := 0
			for _, x := range items {
				it := object(x)
				if nn(it["itemID"]) == 2055 && nn(it["count"]) > 0 {
					count = nn(it["count"])
					if count > 2 {
						count = 2
					}
					break
				}
			}
			if count != r.LatestWardCount {
				r.LatestWardCount = count
				changed = true
			}
		}
		t.history.Records[key] = r
	}
	if changed {
		t.save()
	}
}
func (t *QuestPurchaseTracker) Decorate(game map[string]any) {
	if t.history.Version != 2 {
		return
	}
	for _, raw := range list(game["allPlayers"]) {
		p := object(raw)
		key := questRoleKey(p)
		if !strings.HasSuffix(key, ":BOTTOM") {
			continue
		}
		// Completion is independent of boot ownership. Publish it even if the
		// first boots have not been bought/reported or a known boot was sold.
		delete(p, questBotCompletedKey)
		r := t.history.Records[key]
		if r == nil || !r.Completed {
			continue
		}
		p[questBotCompletedKey] = true
		if r.LatestBoot == nil {
			continue
		}
		items := list(p["items"])
		if questExtraBoot(items) != nil {
			continue
		}
		if questMarker(items) && questRegularBoot(items) != nil {
			continue
		}
		occupied := map[int]bool{}
		for _, x := range items {
			it := object(x)
			if nn(it["itemID"]) > 0 {
				occupied[nn(it["slot"])] = true
			}
		}
		slot := 7
		if occupied[slot] {
			slot = 8
		}
		if occupied[slot] {
			continue
		}
		entry := map[string]any{"slot": float64(slot), "count": float64(1), "riftboardPurchaseHistory": true}
		if questRegularBoot(items) != nil {
			entry["itemID"] = float64(1207)
			entry["displayName"] = "Bot Lane Quest Reward"
			entry["riftboardInferredQuestCompletion"] = true
		} else {
			entry["itemID"] = float64(r.LatestBoot.ItemID)
			entry["displayName"] = r.LatestBoot.DisplayName
			entry["riftboardInferredQuestBoots"] = true
		}
		p["items"] = append(items, entry)
	}
}
