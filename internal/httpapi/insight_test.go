package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/app"
	"github.com/sodikinnaa/waha-leads/internal/store"
)

func analysisJSON(intent string, conf float64, evidence string) string {
	b, _ := json.Marshal(map[string]any{"intent": intent, "confidence": conf, "evidence": evidence, "stage": "pertimbangan",
		"summary": "Ibu mencari bimbel untuk anak kelas 6.", "facts": []map[string]string{{"kind": "kebutuhan", "text": "Anak kelas 6"}}, "next_action": "Kirim rincian biaya"})
	return string(b)
}

// setupInsight: leads yang diimpor, dichat, lalu membalas; analisis menyala.
func setupInsight(t *testing.T) *followEnv {
	t.Helper()
	fe := setupFollow(t)
	if code := fe.call("PUT", "/api/insights/config", map[string]any{"enabled": true, "daily_limit": 50}, nil); code != 200 {
		t.Fatalf("nyalakan analisis: %d", code)
	}
	fe.now = fe.start.Add(time.Hour)
	return fe
}

func (fe *followEnv) says(id, body, answer string, t *testing.T) {
	t.Helper()
	fe.reply(t, id, body)
	fe.ai.mu.Lock()
	fe.ai.reply = answer
	fe.ai.mu.Unlock()
	fe.now = fe.now.Add(2 * time.Minute)
}

func (fe *followEnv) insight(t *testing.T) app.LeadInsight {
	t.Helper()
	var out app.LeadInsight
	if code := fe.call("GET", fmt.Sprintf("/api/leads/%d/insight", fe.lead.ID), nil, &out); code != 200 {
		t.Fatalf("insight: %d", code)
	}
	return out
}

func TestAnalisisLeads(t *testing.T) {
	fe := setupInsight(t)
	ctx := context.Background()
	fe.reply(t, "A1", "berapa biayanya kak?")
	if n := fe.app.InsightTick(ctx); n != 0 {
		t.Fatal("pesan yang baru masuk harus ditunggu dulu")
	}
	fe.says("A2", "untuk anak kelas 6", analysisJSON("tanya_harga", 0.9, "berapa biayanya"), t)
	if n := fe.app.InsightTick(ctx); n != 1 {
		t.Fatalf("dianalisis %d", n)
	}
	if n := fe.app.InsightTick(ctx); n != 0 {
		t.Fatal("pesan yang sama tidak dianalisis dua kali")
	}
	got := fe.insight(t)
	if got.Insight == nil || got.Insight.Intent != "tanya_harga" || got.Insight.Evidence != "berapa biayanya" || got.Score != 53 || len(got.Reasons) != 3 || len(got.History) != 1 || got.NeedsHuman {
		t.Fatalf("%+v %+v", got, got.Insight)
	}
	ask := fe.ai.asked[len(fe.ai.asked)-1]
	if !strings.Contains(ask, "berapa biayanya kak?") || strings.Contains(ask, fe.lead.Phone) {
		t.Fatalf("prompt: %s", ask)
	}

	// Ingatan lama ikut dikirim, dan dipakai saat menulis follow up.
	fe.says("A3", "mau daftar ya", analysisJSON("siap_beli", 0.95, "mau daftar"), t)
	fe.app.InsightTick(ctx)
	if ask := fe.ai.asked[len(fe.ai.asked)-1]; !strings.Contains(ask, "Ibu mencari bimbel") {
		t.Fatal("ingatan lama tidak ikut dikirim")
	}
	if got = fe.insight(t); !got.NeedsHuman || len(got.History) != 2 {
		t.Fatalf("siap beli harus diserahkan ke orang: %+v", got)
	}
	var st app.InsightStatus
	fe.call("GET", "/api/insights", nil, &st)
	if st.Total != 1 || !st.Leads[0].NeedsHuman || st.AnalyzedToday != 2 {
		t.Fatalf("daftar: %+v", st)
	}
	// Selesai sendiri setelah kita membalas.
	fe.app.Store.RecordMessage(ctx, "true_x_JAWAB", fe.lead.Phone, store.Message{Server: "vps1", Session: "nomor1", ChatID: fe.lead.Phone + "@c.us", FromMe: true, Body: "siap Bu", TS: fe.now.Unix()})
	if got = fe.insight(t); got.NeedsHuman {
		t.Fatal("handover harus selesai setelah dibalas")
	}
	fe.now = fe.now.AddDate(0, 0, 2)
	fe.ai.reply = "Halo Bu"
	fe.draft(t, 1)
	if ask := fe.ai.asked[len(fe.ai.asked)-1]; !strings.Contains(ask, "Anak kelas 6") {
		t.Fatal("draft follow up harus memakai ingatan")
	}
	if len(fe.kiriman()) != 0 {
		t.Fatal("analisis tidak boleh mengirim pesan")
	}
}

func TestAnalisisOptOut(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		body, answer string
		out          bool
		intent       string
		human        bool
		asks         int
	}{
		"kata jelas, tanpa AI":    {"jangan chat saya lagi", "", true, "opt_out", false, 0},
		"AI yakin, kutipan nyata": {"saya terganggu, sudah cukup", analysisJSON("opt_out", 0.95, "saya terganggu"), true, "opt_out", false, 1},
		"kutipan karangan":        {"oke makasih", analysisJSON("opt_out", 0.95, "jangan hubungi saya"), false, "penolakan", true, 1},
		"AI kurang yakin":         {"hmm sudah cukup", analysisJSON("opt_out", 0.6, "sudah cukup"), false, "penolakan", true, 1},
	} {
		fe := setupInsight(t)
		n := len(fe.ai.asked)
		fe.says("O", c.body, c.answer, t)
		if c.asks == 0 {
			// STOP tidak dianalisis otomatis; analisis manual mencatatnya tanpa AI.
			if fe.app.InsightTick(ctx) != 0 {
				t.Errorf("%s: kontak STOP tidak perlu dianalisis", name)
			}
			fe.call("POST", fmt.Sprintf("/api/leads/%d/insight", fe.lead.ID), nil, nil)
		} else {
			fe.app.InsightTick(ctx)
		}
		got := fe.insight(t)
		if got.OptOut != c.out || got.Insight == nil || got.Insight.Intent != c.intent || got.NeedsHuman != c.human || len(fe.ai.asked)-n != c.asks {
			t.Errorf("%s: %+v %+v, AI dipanggil %d", name, got, got.Insight, len(fe.ai.asked)-n)
		}
		if c.out && got.Score != 0 {
			t.Errorf("%s: skor harus 0", name)
		}
	}
}

func TestAnalisisLewatiChatPribadiDanGagal(t *testing.T) {
	fe := setupInsight(t)
	ctx := context.Background()
	fe.app.Store.RecordMessage(ctx, "false_x_MAMA", "6281333344444", store.Message{Server: "vps1", Session: "nomor1", ChatID: "6281333344444@c.us", Body: "nak sudah makan?", TS: fe.now.Unix()})
	fe.now = fe.now.Add(5 * time.Minute)
	n := len(fe.ai.asked)
	if fe.app.InsightTick(ctx) != 0 || len(fe.ai.asked) != n {
		t.Fatal("chat pribadi tidak boleh dikirim ke AI")
	}
	// Jawaban ngawur: dicoba sekali lagi, lalu ditahan dan alasannya tampil.
	fe.says("G", "halo", "maaf saya tidak bisa", t)
	if fe.app.InsightTick(ctx) != 0 || len(fe.ai.asked)-n != 2 {
		t.Fatalf("harus diulang sekali: %d", len(fe.ai.asked)-n)
	}
	fe.app.InsightTick(ctx)
	var st app.InsightStatus
	fe.call("GET", "/api/insights", nil, &st)
	if len(fe.ai.asked)-n != 2 || !strings.Contains(st.Error, "tidak bisa dibaca") {
		t.Fatalf("harus ditahan: %d %q", len(fe.ai.asked)-n, st.Error)
	}
	// Batas harian.
	fe.call("PUT", "/api/insights/config", map[string]any{"enabled": true, "daily_limit": 2}, nil)
	if fe.app.InsightTick(ctx) != 0 || len(fe.ai.asked)-n != 2 {
		t.Fatal("batas harian dilewati")
	}
}

func TestBiayaAIDanAudit(t *testing.T) {
	fe := setupInsight(t)
	in := map[string]any{"name": "Utama", "kind": "custom", "base_url": fe.ai.url, "model": "model-a", "price_in": 2.0, "price_out": 10.0}
	if code := fe.call("PUT", fmt.Sprintf("/api/ai/providers/%d", fe.prov.ID), in, nil); code != 200 {
		t.Fatalf("isi harga: %d", code)
	}
	fe.says("H", "berapa ya", analysisJSON("tanya_harga", 1, "berapa ya"), t)
	fe.app.InsightTick(context.Background())
	rows, err := fe.app.Store.AIUsageSummary(context.Background(), fe.start.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range rows {
		if r.Purpose == "analisis" {
			// 1000 token masuk dan 100 keluar per permintaan di server tiruan.
			found = r.Calls == 1 && r.TokensIn == 1000 && r.TokensOut == 100 && r.CostUSD > 0.00299 && r.CostUSD < 0.00301 && r.Unpriced == 0
		}
	}
	if !found {
		t.Fatalf("pemakaian: %+v", rows)
	}

	fe.call("POST", "/api/ai/providers", map[string]any{"name": "Lain", "kind": "custom", "base_url": fe.ai.url, "api_key": aiKey, "model": "model-b"}, nil)
	fe.callTool(t, "/mcp/admin", "token-admin", "send_message", map[string]any{"session": "nomor1", "to": "6282222222222", "text": "isi rahasia pesan"})
	fe.callTool(t, "/mcp/admin", "token-admin", "list_leads", map[string]any{})
	_, r := fe.callTool(t, "/mcp/admin", "token-admin", "audit_log", map[string]any{})
	text, _ := resultText(t, r)
	for _, want := range []string{"POST /api/ai/providers", `"send_message"`, "pratinjau", `"mcp-admin"`, `"login"`} {
		if !strings.Contains(text, want) {
			t.Errorf("audit log tidak memuat %s", want)
		}
	}
	for _, bad := range []string{aiKey, "isi rahasia pesan", "rahasia-admin-123", "list_leads"} {
		if strings.Contains(text, bad) {
			t.Errorf("audit log memuat %q", bad)
		}
	}
	if _, r := fe.callTool(t, "/mcp", "token-harian", "audit_log", map[string]any{}); r["error"] == nil {
		t.Error("audit log tidak boleh dibaca dengan token harian")
	}
}

func TestMCPIntelijen(t *testing.T) {
	fe := setupInsight(t)
	fe.says("M", "berapa biayanya", analysisJSON("tanya_harga", 1, "berapa biayanya"), t)
	args := map[string]any{"lead_id": fe.lead.ID}
	tool := func(name string, args map[string]any) (string, bool) {
		t.Helper()
		_, r := fe.callTool(t, "/mcp/admin", "token-admin", name, args)
		return resultText(t, r)
	}
	if text, isErr := tool("analyze_lead", args); isErr || !strings.Contains(text, `"tanya_harga"`) {
		t.Fatalf("analyze_lead: %s", text)
	}
	if text, _ := tool("list_hot_leads", map[string]any{"intent": "tanya_harga"}); !strings.Contains(text, `"total": 1`) || !strings.Contains(text, "Menanyakan harga") {
		t.Fatalf("list_hot_leads: %s", text)
	}
	if text, isErr := tool("list_hot_leads", map[string]any{"intent": "ngawur"}); !isErr {
		t.Fatalf("intent salah harus ditolak: %s", text)
	}
	tool("save_lead_memory", map[string]any{"lead_id": fe.lead.ID, "summary": "Ibu dua anak", "facts": []string{"Anak kelas 6", "Bisa hari Sabtu"}})
	got := fe.insight(t)
	if got.Insight.Summary != "Ibu dua anak" || len(got.Insight.Facts) != 2 || got.Insight.Facts[0].Kind != "kebutuhan" || got.Insight.Intent != "tanya_harga" {
		t.Fatalf("ingatan: %+v", got.Insight)
	}
	if _, isErr := tool("save_lead_memory", args); !isErr {
		t.Fatal("tanpa isi tidak boleh menghapus ingatan")
	}
	for _, name := range []string{"analyze_lead", "save_lead_memory", "resolve_handover"} {
		if _, r := fe.callTool(t, "/mcp", "token-harian", name, args); r["error"] == nil {
			t.Errorf("%s tidak boleh ada di token harian", name)
		}
	}
	if len(fe.kiriman()) != 0 {
		t.Fatal("tidak boleh ada pesan terkirim")
	}
}
