package httpapi

import (
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/app"
)

func TestAutoBalasMengutip(t *testing.T) {
	quote := func(m map[string]any) string { s, _ := m["reply_to"].(string); return s }
	id := func(re *replyEnv, key string) string { return "false_" + re.lead.Phone + "@c.us_" + key }

	t.Run("pesan terakhir di rombongannya", func(t *testing.T) {
		re := setupReply(t, true)
		re.in(t, "A", "Halo kak")
		re.now = re.now.Add(5 * time.Second)
		re.in(t, "B", "mau tanya")
		// Webhook yang datang terlambat: bukan yang terakhir.
		re.hook(t, id(re, "C"), re.lead.Phone+"@c.us", "", "permisi", map[string]any{"timestamp": re.now.Unix() - 3})
		re.tick(30 * time.Second)
		if got := quote(re.wantSent(t, 1)[0]); got != id(re, "B") {
			t.Fatalf("kutipan: %q", got)
		}
	})

	t.Run("draft yang disetujui", func(t *testing.T) {
		re := setupReply(t, false)
		re.in(t, "A", "Halo kak")
		re.tick(30 * time.Second)
		if err := re.app.ApproveReply(t.Context(), re.state(t).Open[0].ID, "Halo Bu"); err != nil {
			t.Fatal(err)
		}
		re.tick(time.Second)
		if got := quote(re.wantSent(t, 1)[0]); got != id(re, "A") {
			t.Fatalf("kutipan: %q", got)
		}
	})

	t.Run("lid", func(t *testing.T) {
		re := setupReply(t, true)
		re.lid(false)
		re.hook(t, "false_777@lid_Q", "777@lid", "", "Halo kak", nil)
		re.lid(true)
		re.tick(30 * time.Second)
		if got := quote(re.wantSent(t, 1)[0]); got != "false_777@lid_Q" {
			t.Fatalf("kutipan: %q", got)
		}
	})

	t.Run("lid digabung ke nomornya", func(t *testing.T) {
		re := setupReply(t, true)
		re.lid(false)
		re.hook(t, "false_777@lid_Q", "777@lid", "", "Halo kak", nil)
		re.now = re.now.Add(5 * time.Second)
		re.in(t, "B", "mau tanya")
		re.lid(true)
		re.tick(60 * time.Second)
		if got := quote(re.wantSent(t, 1)[0]); got != id(re, "B") {
			t.Fatalf("kutipan: %q", got)
		}
	})

	t.Run("ditolak karena kutipannya", func(t *testing.T) {
		re := setupReply(t, true)
		re.waha.noQuote = true
		re.in(t, "A", "Halo kak")
		re.tick(30 * time.Second)
		if got := re.wantSent(t, 1)[0]; quote(got) != "" || got["text"] != "Baik Bu, kami bantu ya." {
			t.Fatalf("%v", got)
		}
		if h := re.history(t); h[0].Status != "sent" {
			t.Fatalf("%+v", h)
		}
		re.tick(time.Minute)
		re.wantSent(t, 1)
	})

	t.Run("hasil tidak pasti tidak diulang", func(t *testing.T) {
		re := setupReply(t, true)
		re.waha.dropReply = true
		re.in(t, "A", "Halo kak")
		re.tick(30 * time.Second)
		re.tick(time.Minute)
		re.wantSent(t, 1)
		if h := re.history(t); h[0].Status != "uncertain" {
			t.Fatalf("%+v", h)
		}
	})

	t.Run("ditolak karena hal lain", func(t *testing.T) {
		re := setupReply(t, true)
		re.waha.refused = map[string]bool{"nomor1": true}
		re.in(t, "A", "Halo kak")
		re.tick(30 * time.Second)
		re.wantSent(t, 0)
		if h := re.history(t); h[0].Status != "handover" {
			t.Fatalf("%+v", h)
		}
	})

	t.Run("kiriman manual tidak mengutip", func(t *testing.T) {
		re := setupReply(t, true)
		re.kirimDashboard(t, "Halo dari CS")
		if _, ok := re.wantSent(t, 1)[0]["reply_to"]; ok {
			t.Fatal("tidak boleh ada kutipan")
		}
	})
}

// Bentuk replyTo di riwayat NOWEB: id tanpa chatId, body bisa null.
func TestKutipanDiChat(t *testing.T) {
	re := setupReply(t, true)
	chat, now := re.lead.Phone+"@c.us", time.Now().Unix()
	re.waha.history = map[string][]map[string]any{chat: { // terbaru dulu
		{"id": "true_" + chat + "_E", "timestamp": now, "to": chat, "fromMe": true, "body": "bentuk asing", "replyTo": "teks"},
		{"id": "false_" + chat + "_D", "timestamp": now - 1, "from": chat, "fromMe": false, "body": "yang lama", "replyTo": map[string]any{"id": "HILANG", "participant": "6281111111111@c.us", "body": "pesan kita dulu"}},
		{"id": "true_" + chat + "_C", "timestamp": now - 2, "to": chat, "fromMe": true, "body": "ada", "replyTo": map[string]any{"id": "B", "participant": "777@lid", "body": nil, "hasMedia": false, "_data": map[string]any{"x": 1}}},
		{"id": "false_" + chat + "_B", "timestamp": now - 3, "from": chat, "fromMe": false, "body": "ada les?", "replyTo": map[string]any{"id": "A", "participant": "1@lid", "body": "Halo"}},
		{"id": "true_" + chat + "_A", "timestamp": now - 4, "to": chat, "fromMe": true, "body": "Halo", "replyTo": nil},
	}}
	var out struct{ Messages []app.InboxMessage }
	if code := re.call("GET", "/api/inbox/messages?server=vps1&session=nomor1&chat="+chat, nil, &out); code != 200 {
		t.Fatalf("ruang chat: %d", code)
	}
	got := map[string]app.InboxQuote{}
	for _, m := range out.Messages {
		if m.Quote != nil {
			got[m.Body] = *m.Quote
		}
	}
	want := map[string]app.InboxQuote{"ada": {Body: "ada les?", From: "contact"}, "ada les?": {Body: "Halo", From: "me"}, "yang lama": {Body: "pesan kita dulu", From: "me"}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s: %+v, harusnya %+v", k, got[k], w)
		}
	}
	// Webhook dengan bentuk kutipan yang tidak dikenal tetap diproses.
	re.hook(t, "false_"+chat+"_Z", chat, "", "halo", map[string]any{"replyTo": "teks"})
	if open := re.state(t).Open; len(open) != 1 || open[0].Incoming != "halo" {
		t.Fatalf("pesannya harus masuk antrean: %+v", open)
	}
}
