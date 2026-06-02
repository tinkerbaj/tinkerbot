package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/gobwas/ws"
	"github.com/gobwas/ws/wsutil"
)

// priceTickMsg carries a live price update from Binance WebSocket.
type priceTickMsg struct {
	Symbol string
	Price  string
	Change string // 24h % change, e.g. "+2.34" or "-1.23"
}

var priceUpdates = make(chan priceTickMsg, 32)

// StartBinanceFeed opens a persistent WebSocket to Binance and sends price
// updates through the priceUpdates channel. Reconnects automatically.
func StartBinanceFeed(symbols []string) {
	go func() {
		for {
			runFeed(symbols)
			time.Sleep(5 * time.Second) // pause before reconnect
		}
	}()
}

func runFeed(symbols []string) {
	streams := make([]string, len(symbols))
	for i, s := range symbols {
		streams[i] = strings.ToLower(s) + "@miniTicker"
	}
	url := "wss://stream.binance.com:9443/stream?streams=" + strings.Join(streams, "/")

	conn, _, _, err := ws.DefaultDialer.Dial(context.Background(), url)
	if err != nil {
		return
	}
	defer conn.Close()

	for {
		data, err := wsutil.ReadServerText(conn)
		if err != nil {
			return
		}

		// Combined stream wraps each message in {"stream":"...","data":{...}}
		var envelope struct {
			Data struct {
				Symbol string `json:"s"` // e.g. "BTCUSDT"
				Close  string `json:"c"` // last price
				Open   string `json:"o"` // 24h open
			} `json:"data"`
		}
		if json.Unmarshal(data, &envelope) != nil {
			continue
		}
		d := envelope.Data
		if d.Symbol == "" {
			continue
		}

		change := ""
		if d.Open != "" && d.Close != "" {
			var o, c float64
			if _, err1 := parseFloat(d.Open, &o); err1 == nil {
				if _, err2 := parseFloat(d.Close, &c); err2 == nil && o != 0 {
					pct := (c - o) / o * 100
					if pct >= 0 {
						change = "+" + formatPct(pct)
					} else {
						change = formatPct(pct)
					}
				}
			}
		}

		select {
		case priceUpdates <- priceTickMsg{Symbol: d.Symbol, Price: formatPrice(d.Close), Change: change}:
		default:
		}
	}
}

// WaitForPrice returns a Bubble Tea Cmd that blocks until the next price tick
// (or times out after 60s to avoid a permanently blocked goroutine).
func WaitForPrice() tea.Cmd {
	return func() tea.Msg {
		select {
		case msg := <-priceUpdates:
			return msg
		case <-time.After(60 * time.Second):
			return priceTickMsg{} // empty — Update will re-subscribe
		}
	}
}

// ── number formatting ──────────────────────────────────────────────────────

func parseFloat(s string, out *float64) (float64, error) {
	var v float64
	_, err := fmt.Sscanf(s, "%f", &v)
	if out != nil {
		*out = v
	}
	return v, err
}

func formatPrice(s string) string {
	v, err := parseFloat(s, nil)
	if err != nil {
		return s
	}
	if v >= 1000 {
		return addCommas(fmt.Sprintf("%.0f", v))
	}
	if v >= 1 {
		return fmt.Sprintf("%.2f", v)
	}
	return fmt.Sprintf("%.4f", v)
}

func addCommas(s string) string {
	n := len(s)
	if n <= 3 {
		return s
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (n-i)%3 == 0 {
			b.WriteRune(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

func formatPct(f float64) string {
	return fmt.Sprintf("%.2f%%", f)
}
