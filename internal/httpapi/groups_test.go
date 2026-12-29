package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/app"
	"github.com/sodikinnaa/waha-leads/internal/store"
	"github.com/sodikinnaa/waha-leads/internal/waha"
)

const groupPath = "/api/inbox/messages?server=vps1&session=nomor1&chat=99%40g.us"

func setupGroups(t *testing.T) (*env, func(method, path string, body, out any) int) {
	t.Helper()
	e := setup(t)
	e.app.Cfg.PublicURL = "https://leads.example.com"
	e.app.Cfg.WebhookBaseURL = "https://leads.example.com"
	call := adminLogin(t, e)
	for _, path := range []string{"/api/inbox/groups?server=vps1&session=nomor1", groupPath} {
		if code := call("GET", path, nil, nil); code != 403 {
			t.Fatalf("nomor di luar Chat harus 403: %s %d", path, code)
		}
	}
	call("POST", "/api/sessions/vps1/nomor1/webhook", map[string]bool{"on": true}, nil)
	return e, call
}

func overviewRow(id, name string, ts int64) map[string]any {
	return map[string]any{"id": id, "name": name, "lastMessage": map[string]any{"timestamp": ts, "fromMe": false, "body": "x"}}
}

// Grup punya daftar sendiri, dan grup ramai tidak menggeser chat pribadi.
func TestGrupTerpisah(t *testing.T) {
	e, call := setupGroups(t)
	now := time.Now().Unix()
	rows := []map[string]any{}
	for i := range 7 { // grup lain yang lebih ramai dari semua chat pribadi
		rows = append(rows, overviewRow(fmt.Sprintf("7%d@g.us", i), "", now-int64(i)))
	}
	for i := range 6 {
		rows = append(rows, overviewRow(fmt.Sprintf("628120000000%d@c.us", i), "", now-100-int64(i)))
	}
	rows = append(rows, overviewRow("99@g.us", "", now-500), overviewRow("5@newsletter", "", now-600))
	e.waha.mu.Lock()
	e.waha.overview = rows
	e.waha.mu.Unlock()

	var list struct {
		Chats    []app.InboxChat
		Warnings []string
	}
	call("GET", "/api/inbox/chats?limit=5", nil, &list)
	if len(list.Chats) != 5 {
		t.Fatalf("harus tetap 5 chat pribadi: %+v", list)
	}
	for i, c := range list.Chats {
		if c.ChatID != fmt.Sprintf("628120000000%d@c.us", i) {
			t.Errorf("urutan %d: %s", i, c.ChatID)
		}
	}
	// WAHA palsu: nomor ini mengikuti grup "Sales" (99@g.us) yang sedang sepi.
	call("GET", "/api/inbox/groups?limit=1", nil, &list)
	if len(list.Chats) != 1 || list.Chats[0].ChatID != "99@g.us" || list.Chats[0].Name != "Sales" || list.Chats[0].LeadID != 0 || len(list.Warnings) != 0 {
		t.Fatalf("daftar grup: %+v", list)
	}
}

func TestIsiGrup(t *testing.T) {
	e, call := setupGroups(t)
	ctx := context.Background()
	if _, err := e.app.Store.ImportLeads(ctx, []store.Lead{{Phone: "6282222222222", Name: "Bimbel A"}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	msg := func(n int, participant string, data map[string]any) map[string]any {
		return map[string]any{"id": fmt.Sprintf("false_99@g.us_M%d_%s", n, participant), "timestamp": now - 100 + int64(n),
			"from": "99@g.us", "to": "99@g.us", "participant": participant, "fromMe": false, "body": fmt.Sprint(n), "_data": data}
	}
	mine := msg(9, "6281111111111@c.us", map[string]any{"pushName": "Contoh Usaha"})
	mine["fromMe"] = true
	e.waha.mu.Lock()
	e.waha.history = map[string][]map[string]any{"99@g.us": { // terbaru dulu
		mine,
		msg(8, "111@lid", nil),
		msg(7, "111@lid", nil),
		msg(6, "99887766@lid", nil), // leads, nomornya harus ditanyakan
		msg(5, "99887766@lid", nil),
		msg(4, "222@lid", map[string]any{"key": map[string]any{"participantAlt": "6281300000004:3@s.whatsapp.net"}}),
		msg(3, "6281300000003@c.us", nil),
		msg(2, "333@lid", map[string]any{"pushName": "Budi"}),
		msg(1, "333@lid", nil), // nama diambil dari pesan lain orang yang sama
	}}
	e.waha.mu.Unlock()

	var room struct {
		Messages []app.InboxMessage
		Lead     *store.Lead
	}
	for range 3 { // polling halaman: pencarian @lid tidak diulang
		if code := call("GET", groupPath, nil, &room); code != 200 || room.Lead != nil {
			t.Fatalf("isi grup: %d %+v", code, room.Lead)
		}
	}
	want := []struct{ name, phone string }{
		{"Budi", ""}, {"Budi", ""}, {"", "6281300000003"}, {"", "6281300000004"},
		{"Bimbel A", "6282222222222"}, {"Bimbel A", "6282222222222"}, {"", ""}, {"", ""}, {"", ""},
	}
	if len(room.Messages) != len(want) {
		t.Fatalf("jumlah pesan: %+v", room.Messages)
	}
	for i, w := range want {
		m := room.Messages[i]
		if m.Body != fmt.Sprint(i+1) || m.SenderName != w.name || m.SenderPhone != w.phone || (m.SenderID == "") != m.FromMe {
			t.Errorf("pesan %d: %+v, harus %+v", i+1, m, w)
		}
	}
	e.waha.mu.Lock()
	asks := fmt.Sprint(e.waha.lidAsks)
	e.waha.mu.Unlock()
	if asks != "map[111@lid:1 99887766@lid:1]" {
		t.Errorf("pencarian @lid: %s", asks)
	}

	// Membaca grup dan webhook grup tidak mencatat atau mengubah apa pun.
	raw, _ := json.Marshal(msg(10, "6282222222222@c.us", nil))
	if err := e.app.HandleEvent(ctx, "vps1", waha.Event{Event: "message.any", Session: "nomor1", Payload: raw}); err != nil {
		t.Fatal(err)
	}
	leads, err := e.app.Store.ListLeads(ctx, store.LeadFilter{}, 10)
	if err != nil || len(leads) != 1 || leads[0].Status != "belum_dichat" || leads[0].LastInboundAt != 0 {
		t.Errorf("leads berubah: %+v %v", leads, err)
	}
	db, err := sql.Open("sqlite", e.app.Cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&n); err != nil || n != 0 {
		t.Errorf("pesan grup tercatat: %d %v", n, err)
	}
}

func TestKirimKeGrupDitolak(t *testing.T) {
	e, call := setupGroups(t)
	for _, to := range []string{"99@g.us", " 99@G.us "} {
		var out struct{ Error string }
		in := map[string]string{"to": to, "text": "halo", "server": "vps1", "session": "nomor1"}
		if code := call("POST", "/api/messages/prepare", in, &out); code != 400 || out.Error == "" {
			t.Errorf("teks ke %q: %d %+v", to, code, out)
		}
	}
	fields := map[string]string{"to": "99@g.us", "server": "vps1", "session": "nomor1"}
	if code, out := upload(t, e, adminToken(t, e), fields, "a.pdf", []byte("%PDF-1.4 tes")); code != 400 || !strings.Contains(out.Error, "grup") {
		t.Errorf("file ke grup: %d %+v", code, out)
	}
	// Jalur di luar dashboard (MCP) tidak ikut berubah.
	if _, err := e.app.PrepareSend(context.Background(), "vps1", "nomor1", "99@g.us", "halo"); err != nil {
		t.Errorf("PrepareSend: %v", err)
	}
}
