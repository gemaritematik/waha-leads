package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/app"
	"github.com/sodikinnaa/waha-leads/internal/store"
)

// fakeAI meniru penyedia berformat OpenAI.
type fakeAI struct {
	mu     sync.Mutex
	reply  string
	status int // selain 0: semua permintaan chat dijawab status ini
	asked  []string
	during func() // dijalankan selagi AI "menulis"
	url    string
}

const aiKey = "sk-rahasia-1234567890"

func setupAI(t *testing.T) (*env, *fakeAI, func(method, path string, body any, out any) int) {
	t.Helper()
	e, f := setup(t), &fakeAI{reply: "Halo Bu Rina, bagaimana hasil diskusinya?"}
	mux := http.NewServeMux()
	auth := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Authorization") != "Bearer "+aiKey {
			w.WriteHeader(401)
			fmt.Fprintf(w, `{"error":{"message":"Incorrect API key provided: %s"}}`, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			return false
		}
		return true
	}
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		if auth(w, r) {
			fmt.Fprint(w, `{"data":[{"id":"models/model-b"},{"id":"model-a"}]}`)
		}
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		var in struct {
			Model    string
			Messages []struct{ Content string }
		}
		json.NewDecoder(r.Body).Decode(&in)
		f.mu.Lock()
		reply, status, during := f.reply, f.status, f.during
		all := in.Model
		for _, m := range in.Messages {
			all += "\n" + m.Content
		}
		f.asked = append(f.asked, all)
		f.mu.Unlock()
		if in.Model == "tidak-ada" {
			status = 404
		}
		if status != 0 {
			http.Error(w, `{"error":{"message":"gangguan"}}`, status)
			return
		}
		if during != nil {
			during()
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": reply}}},
			"usage": map[string]int{"prompt_tokens": 1000, "completion_tokens": 100}})
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	e.app.AIHTTP, f.url = srv.Client(), srv.URL+"/v1"
	return e, f, adminLogin(t, e)
}

type followEnv struct {
	*env
	ai    *fakeAI
	call  func(method, path string, body any, out any) int
	now   time.Time
	start time.Time
	lead  *store.Lead
	prov  app.AIProviderInfo
	cfg   map[string]any
}

// setupFollow: satu leads yang kita kirimi pesan, lalu tidak membalas.
func setupFollow(t *testing.T) *followEnv {
	t.Helper()
	e, ai, call := setupAI(t)
	fe := &followEnv{env: e, ai: ai, call: call, start: time.Date(2026, 12, 1, 10, 0, 0, 0, app.WIB)}
	fe.now = fe.start
	e.app.SetClock(func() time.Time { return fe.now })
	e.app.Cfg.PublicURL, e.app.Cfg.WebhookBaseURL = "https://leads.example.com", "https://leads.example.com"
	if _, err := e.app.SetWebhook(context.Background(), "vps1", "nomor1", true); err != nil {
		t.Fatal(err)
	}
	fe.lead = fe.chat(t, "6281234567890", "Ibu Rina")
	if code := call("POST", "/api/ai/providers", map[string]any{"name": "Utama", "kind": "custom", "base_url": ai.url, "api_key": aiKey, "model": "model-a"}, &fe.prov); code != 200 || !fe.prov.Main || fe.prov.Status != "ok" {
		t.Fatalf("tambah penyedia: %d %+v", code, fe.prov)
	}
	var p store.Persona
	if code := call("POST", "/api/personas", map[string]any{"name": "Ramah", "instructions": "Bicara hangat.", "facts": "Biaya 150.000 per bulan"}, &p); code != 200 {
		t.Fatalf("simpan persona: %d", code)
	}
	fe.cfg = map[string]any{"enabled": true, "auto": false, "persona_id": p.ID, "scope": "semua", "days": []int{2, 4, 7}, "start_hour": 8, "end_hour": 20, "daily_limit": 100}
	fe.set(t, nil)
	return fe
}

func (fe *followEnv) set(t *testing.T, change map[string]any) {
	t.Helper()
	for k, v := range change {
		fe.cfg[k] = v
	}
	var out struct{ Error string }
	if code := fe.call("PUT", "/api/followup", fe.cfg, &out); code != 200 {
		t.Fatalf("pengaturan: %d %s", code, out.Error)
	}
}

// chat mencatat satu pesan keluar pada fe.now, seperti dari webhook.
func (fe *followEnv) chat(t *testing.T, phone, name string) *store.Lead {
	t.Helper()
	ctx := context.Background()
	fe.app.Store.ImportLeads(ctx, []store.Lead{{Phone: phone, Name: name, Category: "Orang tua"}})
	l, err := fe.app.Store.RecordMessage(ctx, "true_"+phone+"@c.us_AWAL", phone, store.Message{Server: "vps1", Session: "nomor1", ChatID: phone + "@c.us", FromMe: true, Body: "Halo, ada yang bisa dibantu?", TS: fe.now.Unix()})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func (fe *followEnv) reply(t *testing.T, id, body string) {
	t.Helper()
	p := fe.lead.Phone
	if _, err := fe.app.Store.RecordMessage(context.Background(), "false_"+p+"@c.us_"+id, p, store.Message{Server: "vps1", Session: "nomor1", ChatID: p + "@c.us", Body: body, TS: fe.now.Unix()}); err != nil {
		t.Fatal(err)
	}
}

func (fe *followEnv) status(t *testing.T) app.FollowUpStatus {
	t.Helper()
	var st app.FollowUpStatus
	if code := fe.call("GET", "/api/followup", nil, &st); code != 200 {
		t.Fatalf("status: %d", code)
	}
	return st
}

func (fe *followEnv) draft(t *testing.T, want int) {
	t.Helper()
	if n := fe.app.FollowUpDraftTick(context.Background()); n != want {
		t.Fatalf("draft ditulis %d, harusnya %d (%s)", n, want, fe.status(t).Error)
	}
}

func (fe *followEnv) send(t *testing.T, want int) {
	t.Helper()
	if n := fe.app.FollowUpSendTick(context.Background()); n != want {
		t.Fatalf("terkirim %d, harusnya %d: %+v", n, want, fe.status(t))
	}
}

// kiriman mengembalikan salinan pesan yang diterima WAHA tiruan.
func (fe *followEnv) kiriman() []map[string]any {
	fe.waha.mu.Lock()
	defer fe.waha.mu.Unlock()
	return append([]map[string]any{}, fe.waha.sent...)
}

func (fe *followEnv) drop(on bool) {
	fe.waha.mu.Lock()
	fe.waha.dropReply = on
	fe.waha.mu.Unlock()
}

func (fe *followEnv) approve(t *testing.T, id int64, body string) {
	t.Helper()
	if code := fe.call("POST", fmt.Sprintf("/api/followup/drafts/%d/approve", id), map[string]string{"body": body}, nil); code != 204 {
		t.Fatalf("setujui: %d", code)
	}
}

func TestFollowUpAlurPenuh(t *testing.T) {
	fe := setupFollow(t)
	fe.now = fe.start.Add(47 * time.Hour)
	fe.draft(t, 0) // belum hari ke-2
	fe.now = fe.start.Add(48 * time.Hour)
	fe.draft(t, 1)
	fe.draft(t, 0) // tidak dobel
	fe.send(t, 0)  // belum disetujui

	ask := fe.ai.asked[len(fe.ai.asked)-1]
	if !strings.Contains(ask, "Bicara hangat.") || !strings.Contains(ask, "Biaya 150.000") || !strings.Contains(ask, "ada yang bisa dibantu") || !strings.Contains(ask, "Ibu Rina") {
		t.Fatalf("prompt kurang lengkap: %s", ask)
	}
	if strings.Contains(ask, fe.lead.Phone) {
		t.Fatal("nomor telepon tidak boleh dikirim ke penyedia AI")
	}

	d := fe.status(t).Drafts
	if len(d) != 1 || d[0].Status != "review" || d[0].Step != 1 || d[0].Name != "Ibu Rina" {
		t.Fatalf("draft: %+v", d)
	}
	fe.approve(t, d[0].ID, "Halo Bu Rina, apa kabar?")
	fe.now = time.Date(2026, 12, 3, 21, 0, 0, 0, app.WIB)
	fe.send(t, 0) // di luar jam aktif
	fe.now = time.Date(2026, 12, 4, 9, 0, 0, 0, app.WIB)
	fe.send(t, 1)
	fe.send(t, 0)
	if got := fe.kiriman(); len(got) != 1 || got[0]["text"] != "Halo Bu Rina, apa kabar?" || got[0]["session"] != "nomor1" {
		t.Fatalf("kiriman: %v", got)
	}
	if code := fe.call("POST", fmt.Sprintf("/api/followup/drafts/%d/discard", d[0].ID), nil, nil); code != 400 {
		t.Fatalf("draft terkirim tidak bisa dibuang: %d", code)
	}

	// Ke-2 dua hari kemudian, ke-3 tiga hari setelahnya, lalu berhenti.
	for i, gap := range []int{2, 3} {
		fe.now = fe.now.AddDate(0, 0, gap).Add(-time.Hour)
		fe.draft(t, 0)
		fe.now = fe.now.Add(time.Hour)
		fe.draft(t, 1)
		d = fe.status(t).Drafts
		if len(d) != 1 || d[0].Step != i+2 {
			t.Fatalf("urutan ke-%d: %+v", i+2, d)
		}
		fe.approve(t, d[0].ID, "")
		fe.send(t, 1)
	}
	fe.now = fe.now.AddDate(0, 0, 10)
	fe.draft(t, 0)
	l, _ := fe.app.Store.GetLead(context.Background(), fe.lead.ID)
	if !strings.Contains(l.Notes, "Follow up otomatis dari nomor1") {
		t.Fatalf("catatan: %q", l.Notes)
	}
}

func TestFollowUpBerhentiSaatDibalas(t *testing.T) {
	fe := setupFollow(t)
	fe.now = fe.start.Add(48 * time.Hour)
	fe.draft(t, 1)
	id := fe.status(t).Drafts[0].ID
	fe.approve(t, id, "")
	fe.reply(t, "B1", "maaf baru sempat balas")
	fe.send(t, 0)
	st := fe.status(t)
	if len(st.Drafts) != 0 || len(st.Recent) != 1 || !strings.Contains(st.Recent[0].Reason, "membalas") {
		t.Fatalf("draft harus dibuang: %+v", st)
	}
	fe.now = fe.now.AddDate(0, 0, 5)
	fe.draft(t, 0) // giliran kita membalas, bukan AI

	// Balasan yang hanya ada di WAHA (webhook terlewat) juga terbaca.
	fe2 := setupFollow(t)
	fe2.now = fe2.start.Add(48 * time.Hour)
	fe2.draft(t, 1)
	fe2.approve(t, fe2.status(t).Drafts[0].ID, "")
	fe2.waha.history = map[string][]map[string]any{fe2.lead.Phone + "@c.us": {{"id": "false_x_TERLEWAT", "timestamp": fe2.now.Unix(), "from": fe2.lead.Phone + "@c.us", "fromMe": false, "body": "iya kak"}}}
	fe2.send(t, 0)
	if len(fe2.kiriman()) != 0 || len(fe2.status(t).Drafts) != 0 {
		t.Fatal("balasan di WAHA harus membatalkan draft")
	}

	// Dibalas selagi AI menulis: draftnya tidak disimpan.
	fe3 := setupFollow(t)
	fe3.now = fe3.start.Add(48 * time.Hour)
	fe3.ai.during = func() { fe3.reply(t, "B2", "halo") }
	fe3.draft(t, 0)
}

func TestFollowUpStopDanJadwalManual(t *testing.T) {
	fe := setupFollow(t)
	ctx := context.Background()
	fe.reply(t, "S", "STOP")
	fe.now = fe.start.Add(time.Hour)
	// Kita sempat menulis lagi setelah STOP: tetap tidak di-follow up.
	fe.app.Store.RecordMessage(ctx, "true_x_LAGI", fe.lead.Phone, store.Message{Server: "vps1", Session: "nomor1", ChatID: fe.lead.Phone + "@c.us", FromMe: true, Body: "baik", TS: fe.now.Unix()})
	other := fe.chat(t, "6281111122222", "Pak Budi")
	later := "2026-12-20"
	fe.app.Store.UpdateLead(ctx, other.ID, store.LeadUpdate{NextFollowup: &later})
	fe.now = fe.start.AddDate(0, 0, 5)
	fe.draft(t, 0)
	fe.now = time.Date(2026, 12, 20, 10, 0, 0, 0, app.WIB)
	fe.draft(t, 1)
	if d := fe.status(t).Drafts; d[0].LeadID != other.ID {
		t.Fatalf("yang di-follow up harus Pak Budi: %+v", d)
	}
}

// Orang yang mengirim pesan duluan bisa jadi kontak pribadi: tidak ikut, kecuali
// ditandai minat atau pengaturannya dinyalakan.
func TestFollowUpLewatiKontakMasuk(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		change map[string]any
		minat  bool
		want   int
	}{"bawaan": {}, "ditandai minat": {minat: true, want: 1}, "diikutkan": {change: map[string]any{"include_inbound": true}, want: 1}} {
		fe := setupFollow(t)
		fe.set(t, c.change)
		stop := "tidak_minat"
		fe.app.Store.UpdateLead(ctx, fe.lead.ID, store.LeadUpdate{Status: &stop})
		const p = "6281333344444"
		msg := func(id string, me bool, at int64) *store.Lead {
			l, err := fe.app.Store.RecordMessage(ctx, id, p, store.Message{Server: "vps1", Session: "nomor1", ChatID: p + "@c.us", FromMe: me, Body: "halo nak", TS: at})
			if err != nil {
				t.Fatal(err)
			}
			return l
		}
		l := msg("false_x_M1", false, fe.start.Unix()-60)
		msg("true_x_M2", true, fe.start.Unix())
		if c.minat {
			st := "minat"
			fe.app.Store.UpdateLead(ctx, l.ID, store.LeadUpdate{Status: &st})
		}
		fe.now = fe.start.Add(48 * time.Hour)
		n := len(fe.ai.asked)
		fe.draft(t, c.want)
		if len(fe.ai.asked)-n != c.want {
			t.Errorf("%s: chat dikirim ke AI %d kali", name, len(fe.ai.asked)-n)
		}
	}
}

// Tanpa webhook, balasan tidak tercatat: tidak ada yang ditulis atau dikirim.
func TestFollowUpButuhWebhook(t *testing.T) {
	fe := setupFollow(t)
	fe.now = fe.start.Add(48 * time.Hour)
	fe.draft(t, 1)
	fe.approve(t, fe.status(t).Drafts[0].ID, "")
	fe.chat(t, "6281111122222", "Pak Budi")
	if _, err := fe.app.SetWebhook(context.Background(), "vps1", "nomor1", false); err != nil {
		t.Fatal(err)
	}
	fe.send(t, 0)
	fe.now = fe.now.AddDate(0, 0, 2)
	fe.draft(t, 0)
	if st := fe.status(t); !strings.Contains(st.Error, "webhook") {
		t.Fatalf("alasannya harus tampil: %q", st.Error)
	}
}

func TestFollowUpBuangTidakDitulisUlang(t *testing.T) {
	fe := setupFollow(t)
	fe.now = fe.start.Add(48 * time.Hour)
	fe.draft(t, 1)
	if code := fe.call("POST", fmt.Sprintf("/api/followup/drafts/%d/discard", fe.status(t).Drafts[0].ID), nil, nil); code != 204 {
		t.Fatalf("buang: %d", code)
	}
	fe.now = fe.now.AddDate(0, 0, 3)
	fe.draft(t, 0)
}

func TestFollowUpOtomatis(t *testing.T) {
	fe := setupFollow(t)
	fe.chat(t, "6281111122222", "Pak Budi")
	fe.set(t, map[string]any{"auto": true})
	fe.now = fe.start.Add(48 * time.Hour)
	fe.draft(t, 2)
	fe.send(t, 1) // satu per nomor per jeda
	fe.now = fe.now.Add(59 * time.Minute)
	fe.send(t, 0)
	fe.now = fe.now.Add(32 * time.Minute)
	fe.send(t, 1)

	// Angka, link, dan isian kosong yang tidak dikenal harus ditinjau dulu.
	for text, review := range map[string]bool{
		"Biayanya 150.000 ya Bu":            false,
		"Ada promo Rp99.000 minggu ini":     true,
		"Daftar di https://palsu.example/x": true,
		"Halo [nama], apa kabar?":           true,
		"Cek promonya di bit.ly/promo ya":   true,
		"Lihat tokokita.com ya Bu":          true,
	} {
		fe := setupFollow(t)
		fe.ai.reply = text
		fe.set(t, map[string]any{"auto": true})
		fe.now = fe.start.Add(48 * time.Hour)
		fe.draft(t, 1)
		if d := fe.status(t).Drafts[0]; (d.Status == "review") != review || (d.Reason != "") != review {
			t.Errorf("%q: %+v", text, d)
		}
	}
}

// Pindah ke "Tinjau dulu" menahan yang disetujui otomatis, bukan yang disetujui admin.
func TestFollowUpPindahKeTinjau(t *testing.T) {
	// otomatis: satu draft yang disetujui otomatis dan belum terkirim.
	otomatis := func(t *testing.T) *followEnv {
		fe := setupFollow(t)
		fe.set(t, map[string]any{"auto": true})
		fe.now = fe.start.Add(48 * time.Hour)
		fe.draft(t, 1)
		if d := fe.status(t).Drafts; d[0].Status != "approved" {
			t.Fatalf("harus disetujui otomatis: %+v", d)
		}
		return fe
	}
	tertahan := func(t *testing.T, fe *followEnv) {
		t.Helper()
		if d := fe.status(t).Drafts; len(d) != 1 || d[0].Status != "review" || d[0].Reason == "" {
			t.Fatalf("harus kembali menunggu ditinjau: %+v", d)
		}
	}

	t.Run("hanya yang otomatis", func(t *testing.T) {
		fe := setupFollow(t)
		fe.now = fe.start.Add(time.Hour)
		fe.chat(t, "6281111122222", "Pak Budi")
		fe.now = fe.start.Add(48 * time.Hour)
		fe.draft(t, 1)
		manual := fe.status(t).Drafts[0]
		fe.approve(t, manual.ID, "Disetujui admin")
		fe.set(t, map[string]any{"auto": true})
		fe.now = fe.now.Add(time.Hour)
		fe.draft(t, 1)
		fe.set(t, map[string]any{"auto": false})
		for _, d := range fe.status(t).Drafts {
			if want := map[bool]string{true: "approved", false: "review"}[d.ID == manual.ID]; d.Status != want {
				t.Errorf("%s: %s, harusnya %s", d.Name, d.Status, want)
			}
		}
		fe.send(t, 1)
		fe.now = fe.now.Add(3 * time.Hour)
		fe.send(t, 0)
		if got := fe.kiriman(); len(got) != 1 || got[0]["text"] != "Disetujui admin" {
			t.Fatalf("kiriman: %v", got)
		}
	})
	t.Run("selagi mati", func(t *testing.T) {
		fe := otomatis(t)
		fe.set(t, map[string]any{"enabled": false})
		fe.set(t, map[string]any{"auto": false})
		tertahan(t, fe)
		fe.set(t, map[string]any{"enabled": true})
		fe.send(t, 0)
		fe.approve(t, fe.status(t).Drafts[0].ID, "")
		fe.send(t, 1)
	})
	t.Run("yang otomatis lalu diubah admin", func(t *testing.T) {
		fe := otomatis(t)
		fe.approve(t, fe.status(t).Drafts[0].ID, "Isi dari admin")
		fe.set(t, map[string]any{"auto": false})
		fe.send(t, 1)
	})
	t.Run("di tengah putaran kirim", func(t *testing.T) {
		fe := otomatis(t)
		fe.waha.onCall = func(what string) {
			if what == "messages" {
				fe.set(t, map[string]any{"auto": false})
			}
		}
		fe.send(t, 0)
		tertahan(t, fe)
	})
	t.Run("saat kirimannya gagal", func(t *testing.T) {
		fe := otomatis(t)
		fe.waha.refused = map[string]bool{"nomor1": true}
		fe.waha.onCall = func(what string) {
			if what == "sendText" {
				fe.set(t, map[string]any{"auto": false})
			}
		}
		fe.send(t, 0)
		tertahan(t, fe)
	})
	t.Run("selagi AI menulis", func(t *testing.T) {
		fe := setupFollow(t)
		fe.set(t, map[string]any{"auto": true})
		fe.now = fe.start.Add(48 * time.Hour)
		fe.ai.during = func() { fe.set(t, map[string]any{"auto": false}) }
		fe.draft(t, 1)
		tertahan(t, fe)
		fe.send(t, 0)
	})
}

// Batas 30 hari berlaku juga untuk draft yang sudah ditulis atau disetujui.
func TestFollowUpDraftKedaluwarsa(t *testing.T) {
	for name, c := range map[string]struct {
		auto, approve bool
		days, sent    int
	}{
		"disetujui admin":    {approve: true, days: 90},
		"disetujui otomatis": {auto: true, days: 90},
		"belum ditinjau":     {days: 90},
		"lewat sehari":       {approve: true, days: 31},
		"tepat 30 hari":      {approve: true, days: 30, sent: 1},
	} {
		t.Run(name, func(t *testing.T) {
			fe := setupFollow(t)
			fe.set(t, map[string]any{"auto": c.auto})
			fe.now = fe.start.Add(48 * time.Hour)
			fe.draft(t, 1)
			if c.approve {
				fe.approve(t, fe.status(t).Drafts[0].ID, "")
			}
			fe.set(t, map[string]any{"enabled": false})
			fe.now = fe.start.AddDate(0, 0, c.days)
			fe.send(t, 0)
			fe.set(t, map[string]any{"enabled": true})
			fe.draft(t, 0)
			fe.send(t, c.sent)
			if st := fe.status(t); c.sent == 0 && (len(st.Drafts) != 0 || st.Recent[0].Status != "discarded" || !strings.Contains(st.Recent[0].Reason, "30 hari")) {
				t.Fatalf("harus dibuang dengan alasan: %+v", st)
			}
		})
	}
}

func TestFollowUpKirimTidakPasti(t *testing.T) {
	fe := setupFollow(t)
	fe.set(t, map[string]any{"auto": true})
	fe.now = fe.start.Add(48 * time.Hour)
	fe.draft(t, 1)
	fe.drop(true)
	fe.send(t, 0)
	fe.drop(false)
	fe.now = fe.now.AddDate(0, 0, 1)
	fe.send(t, 0)
	fe.draft(t, 0)
	if st := fe.status(t); len(fe.kiriman()) != 1 || st.Recent[0].Status != "uncertain" {
		t.Fatalf("tidak boleh dikirim ulang: %d %+v", len(fe.kiriman()), st.Recent)
	}
}

func TestFollowUpPenyediaGagalDanBatas(t *testing.T) {
	fe := setupFollow(t)
	fe.chat(t, "6281111122222", "Pak Budi")
	fe.now = fe.start.Add(48 * time.Hour)
	fe.ai.status = 429
	fe.draft(t, 0)
	n := len(fe.ai.asked)
	fe.draft(t, 0)
	if st := fe.status(t); len(fe.ai.asked) != n || !strings.Contains(st.Error, "kuota") {
		t.Fatalf("harus ditahan dan alasannya tampil: %q", st.Error)
	}
	fe.ai.status = 0
	fe.set(t, map[string]any{"daily_limit": 1})
	fe.draft(t, 1)
	fe.draft(t, 0)
	fe.now = fe.now.AddDate(0, 0, 1)
	fe.draft(t, 1)

	// Leads yang sudah terlalu lama tidak ikut.
	old := setupFollow(t)
	old.now = old.start.AddDate(0, 0, 31)
	old.draft(t, 0)
	// Mati = tidak menulis dan tidak mengirim.
	off := setupFollow(t)
	off.set(t, map[string]any{"enabled": false})
	off.now = off.start.AddDate(0, 0, 3)
	off.draft(t, 0)
}

func TestPenyediaAI(t *testing.T) {
	e, ai, call := setupAI(t)
	var out struct {
		Models      []string
		Error       string
		Unreachable bool
	}
	in := map[string]any{"name": "Satu", "kind": "custom", "base_url": ai.url, "api_key": aiKey, "model": "model-a"}
	if code := call("POST", "/api/ai/models", in, &out); code != 200 || fmt.Sprint(out.Models) != "[model-a model-b]" {
		t.Fatalf("daftar model: %d %+v", code, out)
	}
	bad := map[string]any{"kind": "custom", "base_url": ai.url, "api_key": "sk-salah-abcdefgh"}
	if code := call("POST", "/api/ai/models", bad, &out); code != 400 || !strings.Contains(out.Error, "API key ditolak") || strings.Contains(out.Error, "sk-salah") {
		t.Fatalf("key salah: %d %q", code, out.Error)
	}
	for _, u := range []string{"http://api.contoh.com/v1", "ftp://x", "https://user:pw@x.com", ""} {
		if code := call("POST", "/api/ai/models", map[string]any{"kind": "custom", "base_url": u, "api_key": "x"}, &out); code != 400 {
			t.Errorf("%q harus ditolak, dapat %d", u, code)
		}
	}
	if code := call("POST", "/api/ai/providers", map[string]any{"name": "Rusak", "kind": "custom", "base_url": ai.url, "api_key": aiKey, "model": "tidak-ada"}, &out); code != 422 || !out.Unreachable {
		t.Fatalf("model salah: %d %+v", code, out)
	}
	var a, b app.AIProviderInfo
	call("POST", "/api/ai/providers", in, &a)
	in["name"], in["model"] = "Dua", "model-b"
	call("POST", "/api/ai/providers", in, &b)
	if !a.Main || b.Main || a.APIKeyHint != "…7890" {
		t.Fatalf("yang pertama utama: %+v %+v", a, b)
	}
	var raw json.RawMessage
	call("GET", "/api/ai/providers", nil, &raw)
	row, _ := e.app.Store.GetAIProvider(context.Background(), a.ID)
	if strings.Contains(string(raw), aiKey) || strings.Contains(row.APIKeyEnc, aiKey) {
		t.Fatal("API key bocor")
	}
	// Key lama tidak boleh dikirim ke alamat baru.
	if code := call("PUT", fmt.Sprintf("/api/ai/providers/%d", a.ID), map[string]any{"name": "Satu", "kind": "custom", "base_url": "https://jahat.example/v1", "model": "model-a"}, &out); code != 400 || !strings.Contains(out.Error, "isi API key") {
		t.Fatalf("ganti alamat tanpa key: %d %q", code, out.Error)
	}
	if code := call("PUT", fmt.Sprintf("/api/ai/providers/%d", a.ID), map[string]any{"name": "Satu", "kind": "custom", "base_url": ai.url, "model": "model-b"}, &a); code != 200 || a.Model != "model-b" {
		t.Fatalf("ganti model dengan key lama: %d %+v", code, a)
	}
	if code := call("DELETE", fmt.Sprintf("/api/ai/providers/%d", a.ID), nil, &out); code != 400 {
		t.Fatalf("hapus yang utama: %d", code)
	}
	if code := call("POST", fmt.Sprintf("/api/ai/providers/%d/main", b.ID), nil, &b); code != 200 || !b.Main {
		t.Fatalf("jadikan utama: %d %+v", code, b)
	}
	if code := call("DELETE", fmt.Sprintf("/api/ai/providers/%d", a.ID), nil, nil); code != 204 {
		t.Fatalf("hapus: %d", code)
	}
}

// Alamat internal ditolak oleh klien bawaan.
func TestPenyediaAIAlamatInternal(t *testing.T) {
	e := setup(t)
	call := adminLogin(t, e)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("alamat internal dihubungi") }))
	defer srv.Close()
	for _, u := range []string{srv.URL, "https://169.254.169.254/v1", "https://localhost/v1"} {
		if code := call("POST", "/api/ai/models", map[string]any{"kind": "custom", "base_url": u, "api_key": "x"}, nil); code != 400 {
			t.Errorf("%s: %d", u, code)
		}
	}
}

func TestMCPPilihAI(t *testing.T) {
	e, ai, call := setupAI(t)
	in := map[string]any{"name": "Satu", "kind": "custom", "base_url": ai.url, "api_key": aiKey, "model": "model-a"}
	call("POST", "/api/ai/providers", in, nil)
	in["name"], in["model"], in["force"] = "Dua", "tidak-ada", true
	call("POST", "/api/ai/providers", in, nil)
	tool := func(path, token, name string, args map[string]any) (string, bool) {
		t.Helper()
		_, r := e.callTool(t, path, token, name, args)
		return resultText(t, r)
	}
	text, isErr := tool("/mcp", "token-harian", "check_ai_health", map[string]any{})
	var res struct {
		Providers []app.AIProviderInfo
		Sehat     []string
	}
	if err := json.Unmarshal([]byte(text), &res); err != nil || isErr || len(res.Providers) != 2 || fmt.Sprint(res.Sehat) != "[Satu]" {
		t.Fatalf("check_ai_health: %s", text)
	}
	if strings.Contains(text, aiKey) {
		t.Fatal("API key bocor lewat MCP")
	}
	if text, _ := tool("/mcp", "token-harian", "list_ai_models", map[string]any{"name": "dua", "q": "B"}); !strings.Contains(text, "model-b") || strings.Contains(text, `"model-a"`) {
		t.Fatalf("list_ai_models: %s", text)
	}
	// Token harian tidak bisa mengubah.
	for _, name := range []string{"select_ai", "save_persona"} {
		if _, r := e.callTool(t, "/mcp", "token-harian", name, map[string]any{}); r["error"] == nil {
			t.Fatalf("%s tidak boleh ada di token harian", name)
		}
	}
	main := func() string {
		p, err := e.app.FindAI(context.Background(), "")
		if err != nil {
			t.Fatal(err)
		}
		return p.Name + "/" + p.Model
	}
	if text, isErr := tool("/mcp/admin", "token-admin", "select_ai", map[string]any{"name": "Dua"}); !isErr || main() != "Satu/model-a" {
		t.Fatalf("yang gagal dites tidak boleh dipilih: %s", text)
	}
	if text, isErr := tool("/mcp/admin", "token-admin", "select_ai", map[string]any{"name": "Dua", "model": "model-b"}); isErr || main() != "Dua/model-b" {
		t.Fatalf("select_ai: %s", text)
	}

	tool("/mcp/admin", "token-admin", "save_persona", map[string]any{"name": "Ramah", "instructions": "lama", "facts": "fakta"})
	if text, _ := tool("/mcp/admin", "token-admin", "save_persona", map[string]any{"name": "ramah", "instructions": "baru"}); !strings.Contains(text, `"tersimpan": false`) {
		t.Fatalf("mengganti harus minta persetujuan: %s", text)
	}
	tool("/mcp/admin", "token-admin", "save_persona", map[string]any{"name": "ramah", "instructions": "baru", "confirm": true})
	if p, err := e.app.Store.PersonaByName(context.Background(), "Ramah"); err != nil || p.Instructions != "baru" || p.Facts != "fakta" {
		t.Fatalf("persona: %+v %v", p, err)
	}
	var prev struct{ Text string }
	if code := call("POST", "/api/persona-preview", map[string]any{"name": "", "instructions": "x"}, &prev); code != 200 || prev.Text == "" || len(e.waha.sent) != 0 {
		t.Fatalf("coba persona: %d %+v", code, prev)
	}
}

// Dimatikan di tengah putaran kirim: draft berikutnya tidak lagi bisa diambil.
func TestFollowUpDimatikanSaatMengirim(t *testing.T) {
	fe := setupFollow(t)
	ctx := context.Background()
	fe.now = fe.start.Add(48 * time.Hour)
	fe.draft(t, 1)
	id := fe.status(t).Drafts[0].ID
	fe.approve(t, id, "")
	fe.set(t, map[string]any{"enabled": false})
	if ok, err := fe.app.Store.ClaimFollowUp(ctx, id, fe.now); err != nil || ok {
		t.Fatalf("fitur mati, tidak boleh diambil: %v %v", ok, err)
	}
	fe.set(t, map[string]any{"enabled": true})
	fe.send(t, 1)
}
