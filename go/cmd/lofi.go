package main

import (
	"encoding/json"
	"math/rand"
	"os"
)

// LofiTrack is one entry in the lofi playlist.
type LofiTrack struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

var builtinLofi = []LofiTrack{
	// ── Lofi Girl (stable 24/7 live streams) ─────────────────────────────────
	{"lofi hip hop radio · study & relax (Lofi Girl)", "https://www.youtube.com/watch?v=jfKfPfyJRdk"},
	{"lofi hip hop radio · sleep & chill (Lofi Girl)", "https://www.youtube.com/watch?v=rUxyKA_-grg"},

	// ── Chillhop Music ────────────────────────────────────────────────────────
	{"Chillhop Radio · jazzy & lofi beats", "https://www.youtube.com/watch?v=5yx6BWlEVcY"},
	{"Chillhop Essentials Winter 2022", "https://www.youtube.com/watch?v=l7TxwBhtTUY"},

	// ── College Music ─────────────────────────────────────────────────────────
	{"Tokyo 1980s lo-fi hip hop · College Music", "https://www.youtube.com/watch?v=EF6gGFR5J6Y"},
	{"Midnight Snack lofi mix · College Music", "https://www.youtube.com/watch?v=HuFYqnbVbzY"},

	// ── Lofi Fruits Music ─────────────────────────────────────────────────────
	{"Lofi Fruits Radio · 24/7 chill beats", "https://www.youtube.com/watch?v=t5pRs9YfVA8"},
	{"Peach Tea Lofi · Lofi Fruits Music", "https://www.youtube.com/watch?v=LbLsGKvWAXo"},

	// ── Ambient / Jazz lofi ───────────────────────────────────────────────────
	{"Rainy Jazz Café · work & study music", "https://www.youtube.com/watch?v=Dx5qFachd3A"},
	{"Night Jazz & Bossa Nova lofi", "https://www.youtube.com/watch?v=fEvM-OUbaKs"},
	{"Coffee Shop Ambience lofi · 2 hours", "https://www.youtube.com/watch?v=kgx4WGK0oNU"},

	// ── Dreamy / Aesthetic ────────────────────────────────────────────────────
	{"Rainy Night Drive lofi", "https://www.youtube.com/watch?v=lTRiuFIWV54"},
	{"Cozy Rain Window lofi", "https://www.youtube.com/watch?v=mPZkdNFkNps"},
	{"Autumn Lofi · leaves & coffee vibes", "https://www.youtube.com/watch?v=UfMAt0gSS1s"},

	// ── Coding / Focus ────────────────────────────────────────────────────────
	{"Coding in the 90s lofi mix", "https://www.youtube.com/watch?v=lTRiuFIWV54"},
	{"Late Night Coding lofi · dark academia", "https://www.youtube.com/watch?v=NJuSStkIZBg"},
	{"Programmer Music · focus beats", "https://www.youtube.com/watch?v=rPjez8z61rI"},

	// ── Synthwave / City Pop adjacent ────────────────────────────────────────
	{"City Pop Radio · 80s Japanese vibes", "https://www.youtube.com/watch?v=36YnV9STBqc"},
	{"Synthwave lofi · night city drive", "https://www.youtube.com/watch?v=4xDzrJKXOOY"},
}

// allLofi holds built-in + any custom tracks loaded from lofi.json.
var allLofi = loadLofi()

func loadLofi() []LofiTrack {
	tracks := make([]LofiTrack, len(builtinLofi))
	copy(tracks, builtinLofi)

	data, err := os.ReadFile("lofi.json")
	if err != nil {
		return tracks
	}
	var custom []LofiTrack
	if json.Unmarshal(data, &custom) == nil {
		tracks = append(tracks, custom...)
	}
	return tracks
}

// RandomLofi returns a random track from the full list.
func RandomLofi() LofiTrack {
	return allLofi[rand.Intn(len(allLofi))]
}
