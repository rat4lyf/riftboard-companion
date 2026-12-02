package main

import "strings"

// LeagueRegion is a League server the streamer picks in Setup. Its platform ID
// (e.g. EUW1) is sent with each snapshot only so viewers can open public OP.GG
// profiles for the right server. It is not account identity.
type LeagueRegion struct {
	Platform string
	Label    string
}

// Order shown in the Setup dropdown. NA is the default for new installs.
var leagueRegions = []LeagueRegion{
	{"NA1", "North America (NA)"},
	{"EUW1", "Europe West (EUW)"},
	{"EUN1", "Europe Nordic & East (EUNE)"},
	{"KR", "Korea (KR)"},
	{"JP1", "Japan (JP)"},
	{"BR1", "Brazil (BR)"},
	{"LA1", "Latin America North (LAN)"},
	{"LA2", "Latin America South (LAS)"},
	{"OC1", "Oceania (OCE)"},
	{"TR1", "Türkiye (TR)"},
	{"RU", "Russia (RU)"},
	{"ME1", "Middle East (ME)"},
	{"SG2", "Southeast Asia (SEA)"},
	{"TW2", "Taiwan (TW)"},
	{"VN2", "Vietnam (VN)"},
}

const defaultRegion = "NA1"

// normalizeRegion returns a known platform ID, or "" for anything else.
func normalizeRegion(value string) string {
	v := strings.ToUpper(strings.TrimSpace(value))
	for _, r := range leagueRegions {
		if r.Platform == v {
			return v
		}
	}
	return ""
}

func regionIndex(platform string) int {
	for i, r := range leagueRegions {
		if r.Platform == platform {
			return i
		}
	}
	return 0
}
