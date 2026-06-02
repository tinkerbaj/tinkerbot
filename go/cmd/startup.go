package main

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/chromedp/chromedp"
)

// ── weather location (overridable via env vars) ────────────────────────────────

var (
	weatherLat  = 43.8563 // WEATHER_LAT
	weatherLon  = 18.4131 // WEATHER_LON
	weatherCity = "Sarajevo" // WEATHER_CITY
)

// InitWeatherLocation reads WEATHER_LAT / WEATHER_LON / WEATHER_CITY from
// env and overrides the defaults. Call once at startup after loading .env.
func InitWeatherLocation() {
	if s := os.Getenv("WEATHER_LAT"); s != "" {
		var v float64
		if _, err := fmt.Sscanf(s, "%f", &v); err == nil {
			weatherLat = v
		}
	}
	if s := os.Getenv("WEATHER_LON"); s != "" {
		var v float64
		if _, err := fmt.Sscanf(s, "%f", &v); err == nil {
			weatherLon = v
		}
	}
	if s := os.Getenv("WEATHER_CITY"); s != "" {
		weatherCity = s
	}
}

// ── message types ─────────────────────────────────────────────────────────────

// weatherRefreshMsg triggers a periodic weather re-fetch.
type weatherRefreshMsg struct{}

type weatherMsg struct {
	temp        float64
	feelsLike   float64
	windSpeed   float64
	rainChance  int
	code        int
	category    string // sunny | cloudy | fog | rain | snow | storm
	description string
	willRain    bool
	err         error
}

type newsMsg struct {
	headlines []string
	err       error
}

type weatherTickMsg struct{}

// ── commands ──────────────────────────────────────────────────────────────────

// scheduleWeatherRefresh returns a Cmd that fires a weatherRefreshMsg after 30 min.
func scheduleWeatherRefresh() tea.Cmd {
	return tea.Tick(30*time.Minute, func(_ time.Time) tea.Msg { return weatherRefreshMsg{} })
}

func fetchWeatherCmd() tea.Cmd {
	return func() tea.Msg {
		c := &http.Client{Timeout: 10 * time.Second}
		resp, err := c.Get(fmt.Sprintf(
			"https://api.open-meteo.com/v1/forecast"+
				"?latitude=%.4f&longitude=%.4f"+
				"&current=temperature_2m,apparent_temperature,weather_code,wind_speed_10m"+
				"&daily=precipitation_probability_max"+
				"&timezone=auto&forecast_days=1",
			weatherLat, weatherLon,
		))
		if err != nil {
			return weatherMsg{err: err}
		}
		defer resp.Body.Close()

		var d struct {
			Current struct {
				Temp      float64 `json:"temperature_2m"`
				FeelsLike float64 `json:"apparent_temperature"`
				Code      int     `json:"weather_code"`
				Wind      float64 `json:"wind_speed_10m"`
			} `json:"current"`
			Daily struct {
				PrecipProb []int `json:"precipitation_probability_max"`
			} `json:"daily"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&d); err != nil {
			return weatherMsg{err: err}
		}

		rainChance := 0
		if len(d.Daily.PrecipProb) > 0 {
			rainChance = d.Daily.PrecipProb[0]
		}
		cat := wmoCategory(d.Current.Code)
		return weatherMsg{
			temp:        d.Current.Temp,
			feelsLike:   d.Current.FeelsLike,
			windSpeed:   d.Current.Wind,
			rainChance:  rainChance,
			code:        d.Current.Code,
			category:    cat,
			description: wmoDescription(d.Current.Code),
			willRain:    rainChance >= 50,
		}
	}
}

func fetchNewsCmd() tea.Cmd {
	return func() tea.Msg {
		// Primary: fast RSS — works without a browser and has no startup cost.
		if msg := fetchNewsViaRSS(); len(msg.headlines) > 0 {
			return msg
		}
		// Fallback: headless browser for pages that require JavaScript.
		opts, err := allocOptions(true)
		if err != nil {
			return fetchNewsViaRSS() // return whatever RSS got, even empty
		}
		return fetchNewsViaBrowser(opts)
	}
}

// fetchNewsViaBrowser uses a headless CloakBrowser session to extract the top
// headlines from klix.ba by evaluating DOM selectors after the page renders.
func fetchNewsViaBrowser(opts []chromedp.ExecAllocatorOption) newsMsg {
	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), opts...)
	defer allocCancel()
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	var raw string
	err := chromedp.Run(ctx,
		chromedp.Navigate("https://www.klix.ba"),
		chromedp.WaitReady("body"),
		chromedp.Sleep(1200*time.Millisecond),
		chromedp.Evaluate(`
			JSON.stringify(
				[...new Set(
					Array.from(document.querySelectorAll(
						'h2 a, h3 a, .article__title a, .article-title a,'+
						'.story-title a, .vijest a, .item-title a, .naslov a'
					))
					.map(el => el.innerText.trim())
					.filter(t => t.length > 10 && t.length < 180)
				)].slice(0, 5)
			)
		`, &raw),
	)
	if err != nil {
		return newsMsg{err: err}
	}

	var headlines []string
	if err := json.Unmarshal([]byte(raw), &headlines); err != nil {
		return newsMsg{err: err}
	}
	return newsMsg{headlines: headlines}
}

// fetchNewsViaRSS is the fallback when no browser is available.
func fetchNewsViaRSS() newsMsg {
	c := &http.Client{Timeout: 10 * time.Second}
	resp, err := c.Get("https://www.klix.ba/rss")
	if err != nil {
		return newsMsg{err: err}
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return newsMsg{err: err}
	}

	var rss struct {
		Channel struct {
			Items []struct {
				Title string `xml:"title"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal(body, &rss); err != nil {
		return newsMsg{err: err}
	}

	var headlines []string
	for _, item := range rss.Channel.Items {
		if len(headlines) >= 5 {
			break
		}
		if t := strings.TrimSpace(item.Title); t != "" {
			headlines = append(headlines, t)
		}
	}
	return newsMsg{headlines: headlines}
}

func weatherTickCmd() tea.Cmd {
	return tea.Tick(480*time.Millisecond, func(_ time.Time) tea.Msg {
		return weatherTickMsg{}
	})
}

// ── WMO helpers ───────────────────────────────────────────────────────────────

func wmoCategory(code int) string {
	switch {
	case code <= 1:
		return "sunny"
	case code <= 3:
		return "cloudy"
	case code <= 48:
		return "fog"
	case code <= 67:
		return "rain"
	case code <= 77:
		return "snow"
	case code <= 82:
		return "rain"
	case code <= 86:
		return "snow"
	default:
		return "storm"
	}
}

func wmoDescription(code int) string {
	switch {
	case code == 0:
		return "Clear sky"
	case code == 1:
		return "Mainly clear"
	case code == 2:
		return "Partly cloudy"
	case code == 3:
		return "Overcast"
	case code <= 48:
		return "Foggy"
	case code <= 55:
		return "Drizzle"
	case code <= 67:
		return "Rain"
	case code <= 77:
		return "Snow"
	case code <= 82:
		return "Rain showers"
	case code <= 86:
		return "Snow showers"
	case code == 95:
		return "Thunderstorm"
	default:
		return "Heavy storm"
	}
}

// ── ASCII animation frames ────────────────────────────────────────────────────
// Each entry: list of frames → each frame: list of text lines.

var asciiFrames = map[string][][]string{
	"sunny": {
		{`   \  |  /   `, `  ─( ☀ )─  `, `   /  |  \   `},
		{`    \ | /    `, `  ──( ☀ )──  `, `    / | \    `},
		{`    ─ ─ ─    `, `  ─── ☀ ───  `, `    ─ ─ ─    `},
		{`    / | \    `, `  ──( ☀ )──  `, `    \ | /    `},
	},
	"cloudy": {
		{`   .~~~~~.   `, `  ( ☁   ☁ )  `, `   '~~~~~'   `},
		{`   .~~~~~.   `, `  (  ☁   ☁)  `, `   '~~~~~'   `},
	},
	"rain": {
		{`   .~~~~~.   `, `  ( 🌧    )  `, ` ╲ ╲ ╲ ╲ ╲  `, `  ╲ ╲ ╲ ╲   `},
		{`   .~~~~~.   `, `  ( 🌧    )  `, `  ╲ ╲ ╲ ╲ ╲  `, ` ╲ ╲ ╲ ╲    `},
		{`   .~~~~~.   `, `  ( 🌧    )  `, `   ╲ ╲ ╲ ╲ ╲ `, `  ╲ ╲ ╲ ╲   `},
	},
	"snow": {
		{`   .~~~~~.   `, `  (  ☁  ☁ )  `, ` ❄  ❄   ❄  ❄`, `  ❄   ❄  ❄  `},
		{`   .~~~~~.   `, `  (  ☁  ☁ )  `, `  ❄  ❄  ❄   `, ` ❄  ❄   ❄  ❄`},
		{`   .~~~~~.   `, `  (  ☁  ☁ )  `, ` ❄   ❄  ❄  ❄`, `  ❄  ❄   ❄  `},
	},
	"storm": {
		{`   .~~~~~.   `, `  ( ⛈  ⚡ )  `, ` ╲⚡╲ ╲ ╲ ╲  `, `   ╲ ╲ ╲ ╲  `},
		{`   .~~~~~.   `, `  (⚡  ⛈  )  `, `  ╲ ╲ ╲⚡╲ ╲  `, ` ╲ ╲ ╲ ╲    `},
	},
	"fog": {
		{` ──────────  `, `  ─────────  `, ` ──────────  `, `  ─────────  `},
		{`  ─────────  `, ` ──────────  `, `  ─────────  `, ` ──────────  `},
	},
}

var wmoColor = map[string]lipgloss.Color{
	"sunny":  "#FFD700",
	"cloudy": "#A0AEC0",
	"rain":   "#63B3ED",
	"snow":   "#E2E8F0",
	"storm":  "#F6AD55",
	"fog":    "#9CA3AF",
}

// ── styles (startup-specific) ─────────────────────────────────────────────────

var (
	swHeaderStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#4B5563"))
	swCityStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF6B6B")).Bold(true)
	swValueStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#FED7D7"))
	swWarnStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#63B3ED")).Bold(true)
	snBulletStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#FCA5A5"))
	snTextStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#D1D5DB"))
)

// ── render helpers ────────────────────────────────────────────────────────────

// buildWeatherBlock returns a slice of styled lines for the current animation frame.
func buildWeatherBlock(w weatherMsg, frame int) []string {
	frames, ok := asciiFrames[w.category]
	if !ok {
		frames = asciiFrames["cloudy"]
	}
	iconLines := frames[frame%len(frames)]

	col, ok := wmoColor[w.category]
	if !ok {
		col = "#A0AEC0"
	}
	iconStyle := lipgloss.NewStyle().Foreground(col).Bold(true)

	info := []string{
		swCityStyle.Render(weatherCity) + swHeaderStyle.Render("  ·  "+time.Now().Format("Monday, 02 Jan")),
		swValueStyle.Render(fmt.Sprintf("🌡  %.0f°C", w.temp)) + swHeaderStyle.Render(fmt.Sprintf("  feels %.0f°C", w.feelsLike)),
		swValueStyle.Render(fmt.Sprintf("💨  %.0f km/h", w.windSpeed)),
		swValueStyle.Render(fmt.Sprintf("🌤  %s", w.description)),
		swValueStyle.Render(fmt.Sprintf("💧  %d%% rain today", w.rainChance)),
	}

	var lines []string
	lines = append(lines, swHeaderStyle.Render("  ── weather ─────────────────────────────────────"))

	maxH := len(iconLines)
	if len(info) > maxH {
		maxH = len(info)
	}
	for i := 0; i < maxH; i++ {
		iconPart := ""
		if i < len(iconLines) {
			iconPart = iconStyle.Render(fmt.Sprintf("%-14s", iconLines[i]))
		} else {
			iconPart = strings.Repeat(" ", 14)
		}
		infoPart := ""
		if i < len(info) {
			infoPart = "  " + info[i]
		}
		lines = append(lines, "  "+iconPart+infoPart)
	}

	if w.willRain {
		lines = append(lines, "")
		lines = append(lines, "  "+swWarnStyle.Render("  ☔  Rain expected today — don't forget your umbrella!"))
	}

	return lines
}

// buildNewsBlock returns styled lines for the klix.ba headlines.
func buildNewsBlock(headlines []string) []string {
	if len(headlines) == 0 {
		return nil
	}
	lines := []string{
		swHeaderStyle.Render("  ── klix.ba ─────────────────────────────────────"),
	}
	for _, h := range headlines {
		r := []rune(h)
		if len(r) > 74 {
			h = string(r[:73]) + "…"
		}
		lines = append(lines, "  "+snBulletStyle.Render("›  ")+snTextStyle.Render(h))
	}
	return lines
}
