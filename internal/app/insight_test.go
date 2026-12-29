package app

import (
	"strings"
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/store"
)

func TestScoreLead(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, WIB)
	ago := func(d time.Duration) int64 { return now.Add(-d).Unix() }
	in := func(intent string, conf float64) *store.Insight {
		return &store.Insight{Intent: intent, Confidence: conf}
	}
	day := 24 * time.Hour
	for name, c := range map[string]struct {
		g    store.Signals
		want int
	}{
		"belum pernah membalas":   {store.Signals{Lead: store.Lead{Status: "sudah_dichat", LastOutboundAt: ago(day)}, Unanswered: 2}, 0},
		"tanya harga hari ini":    {store.Signals{Lead: store.Lead{Status: "membalas", LastInboundAt: ago(time.Hour)}, Insight: in(IntentPrice, 1), Inbound: 3}, 63},
		"keyakinan setengah":      {store.Signals{Lead: store.Lead{Status: "membalas", LastInboundAt: ago(time.Hour)}, Insight: in(IntentReady, 0.5), Inbound: 1}, 50},
		"siap beli, sangat aktif": {store.Signals{Lead: store.Lead{Status: "minat", LastInboundAt: ago(time.Hour)}, Insight: in(IntentReady, 1), Inbound: 9}, 100},
		"menolak":                 {store.Signals{Lead: store.Lead{Status: "membalas", LastInboundAt: ago(5 * day)}, Insight: in(IntentReject, 1), Inbound: 1}, 0},
		"lama diam":               {store.Signals{Lead: store.Lead{Status: "membalas", LastInboundAt: ago(40 * day)}, Insight: in(IntentInterest, 1), Inbound: 1}, 15},
		"closing":                 {store.Signals{Lead: store.Lead{Status: "deal"}}, 100},
		"stop mengalahkan semua":  {store.Signals{Lead: store.Lead{Status: "deal"}, OptOut: true}, 0},
		"nomor tidak ada":         {store.Signals{Lead: store.Lead{Status: "minat", WACheck: "invalid"}}, 0},
	} {
		got, reasons := ScoreLead(&c.g, now)
		sum := 0
		for _, r := range reasons {
			sum += r.Points
		}
		if got != c.want || sum != got {
			t.Errorf("%s: skor %d, jumlah alasan %d, harusnya %d (%v)", name, got, sum, c.want, reasons)
		}
	}
}

func TestParseAnalysis(t *testing.T) {
	r, err := parseAnalysis("```json\n{\"intent\":\"tanya_harga\",\"confidence\":0.9,\"stage\":\"ngawur\",\"facts\":[{\"kind\":\"\",\"text\":\" anak kelas 6 \"},{\"text\":\"\"}],\"summary\":\"" + strings.Repeat("a", 900) + "\"}\n```")
	if err != nil || r.Intent != IntentPrice || r.Stage != "penjajakan" || len(r.Facts) != 1 || r.Facts[0].Text != "anak kelas 6" || len([]rune(r.Summary)) > 601 {
		t.Fatalf("%+v %v", r, err)
	}
	for _, bad := range []string{"", "tertarik", `{"intent":"beli"}`, `{"intent":"tertarik","confidence":7}`, `{"intent":"tertarik","confidence":"tinggi"}`, `{"intent":`} {
		if _, err := parseAnalysis(bad); err == nil {
			t.Errorf("%q harus ditolak", bad)
		}
	}
}

func TestQuoted(t *testing.T) {
	msgs := []store.Message{{Body: "Jangan  Ganggu saya ya"}, {FromMe: true, Body: "promo minggu ini"}}
	for e, want := range map[string]bool{`"jangan ganggu saya"`: true, "promo minggu ini": false, "": false, "ya": false, "hapus nomor saya": false} {
		if quoted(e, msgs) != want {
			t.Errorf("%q harusnya %v", e, want)
		}
	}
}
