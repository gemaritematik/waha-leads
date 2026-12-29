package httpapi

import (
	"context"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/app"
	"github.com/sodikinnaa/waha-leads/internal/store"
	"github.com/sodikinnaa/waha-leads/internal/waha"
)

const (
	delChat  = "6282222222222@c.us"
	delPhone = "6282222222222"
)

func setupDelete(t *testing.T) (*env, func(method, path string, body, out any) int, int64) {
	t.Helper()
	e := setup(t)
	e.app.Cfg.PublicURL = "https://leads.example.com"
	e.app.Cfg.WebhookBaseURL = "https://leads.example.com"
	call := adminLogin(t, e)
	call("POST", "/api/sessions/vps1/nomor1/webhook", map[string]bool{"on": true}, nil)
	l := e.record(t, "lama1", delChat, "halo lama", time.Now().Add(-time.Hour).Unix())
	e.waha.mu.Lock()
	e.waha.history = map[string][]map[string]any{delChat: {
		{"id": "false_" + delChat + "_lama1", "timestamp": time.Now().Add(-time.Hour).Unix(), "fromMe": false, "body": "halo lama"},
	}}
	e.waha.mu.Unlock()
	return e, call, l
}

// record mengirim pesan masuk lewat jalur webhook dan mengembalikan ID leads-nya.
func (e *env) record(t *testing.T, id, chat, body string, ts int64) int64 {
	t.Helper()
	payload := []byte(`{"id":"false_` + chat + `_` + id + `","timestamp":` + strconv.FormatInt(ts, 10) + `,"from":"` + chat + `","fromMe":false,"body":"` + body + `"}`)
	if err := e.app.HandleEvent(context.Background(), "vps1", waha.Event{Event: "message.any", Session: "nomor1", Payload: payload}); err != nil {
		t.Fatal(err)
	}
	l, err := e.app.Store.GetLeadByPhone(context.Background(), delPhone)
	if err != nil {
		return 0
	}
	return l.ID
}

func chatIDs(call func(method, path string, body, out any) int) map[string]bool {
	var list struct{ Chats []app.InboxChat }
	call("GET", "/api/inbox/chats", nil, &list)
	out := map[string]bool{}
	for _, c := range list.Chats {
		out[c.ChatID] = true
	}
	return out
}

func TestHapusChat(t *testing.T) {
	e, call, lead := setupDelete(t)
	ctx := context.Background()
	if !chatIDs(call)[delChat] {
		t.Fatal("chat harus tampil dulu")
	}
	path := "/api/inbox/chats?server=vps1&session=nomor1&chat=" + url.QueryEscape(delChat)
	if code := call("DELETE", "/api/inbox/chats?server=vps1&session=lain&chat="+url.QueryEscape(delChat), nil, nil); code != 403 {
		t.Errorf("nomor di luar Chat: %d", code)
	}
	if code := call("DELETE", "/api/inbox/chats?server=vps1&session=nomor1&chat=123%40g.us", nil, nil); code == 204 {
		t.Error("grup tidak boleh dihapus")
	}
	if code := call("DELETE", path, nil, nil); code != 204 {
		t.Fatalf("hapus: %d", code)
	}

	got := chatIDs(call)
	if got[delChat] || !got["6283333333333@c.us"] {
		t.Errorf("daftar setelah hapus: %v", got)
	}
	// Leads tetap ada, dan riwayat lama tidak ditarik lagi dari WAHA.
	var detail struct {
		Lead     store.Lead
		Messages []store.Message
	}
	if code := call("GET", "/api/leads/"+strconv.FormatInt(lead, 10), nil, &detail); code != 200 || len(detail.Messages) != 0 {
		t.Errorf("leads: %d, pesan %+v", code, detail.Messages)
	}
	e.record(t, "telat", delChat, "webhook telat", time.Now().Add(-time.Minute).Unix())
	if msgs, _ := e.app.Store.LeadMessages(ctx, lead, 10); len(msgs) != 0 {
		t.Errorf("webhook lama tercatat lagi: %+v", msgs)
	}

	// Pesan baru: hanya itu yang tampil.
	now := time.Now().Add(5 * time.Second).Unix()
	e.waha.mu.Lock()
	e.waha.history[delChat] = append([]map[string]any{{"id": "false_" + delChat + "_baru", "timestamp": now, "fromMe": false, "body": "halo baru"}}, e.waha.history[delChat]...)
	e.waha.mu.Unlock()
	e.record(t, "baru", delChat, "halo baru", now)
	var room struct{ Messages []app.InboxMessage }
	call("GET", "/api/inbox/messages?server=vps1&session=nomor1&chat="+url.QueryEscape(delChat), nil, &room)
	if len(room.Messages) != 1 || room.Messages[0].Body != "halo baru" {
		t.Errorf("isi chat: %+v", room.Messages)
	}
}

func TestHapusLeads(t *testing.T) {
	e, call, lead := setupDelete(t)
	ctx := context.Background()
	if err := e.app.Store.LogEvent(ctx, store.Event{Kind: store.EventSend, LeadID: lead, OK: true}, time.Now()); err != nil {
		t.Fatal(err)
	}
	old, err := e.app.Store.GetLead(ctx, lead)
	if err != nil {
		t.Fatal(err)
	}

	if code := call("POST", "/api/leads/delete", map[string]any{"lead_ids": []int64{}}, nil); code != 400 {
		t.Errorf("tanpa pilihan: %d", code)
	}
	var out struct{ Deleted int }
	if code := call("POST", "/api/leads/delete", map[string]any{"lead_ids": []int64{lead, 9999}}, &out); code != 200 || out.Deleted != 1 {
		t.Fatalf("hapus: %d %+v", code, out)
	}
	if code := call("GET", "/api/leads/"+strconv.FormatInt(lead, 10), nil, nil); code != 404 {
		t.Errorf("leads masih ada: %d", code)
	}
	if msgs, _ := e.app.Store.LeadMessages(ctx, lead, 10); len(msgs) != 0 {
		t.Errorf("pesan tersisa: %+v", msgs)
	}
	// Sinkron yang sedang berjalan saat leads dihapus tidak membuatnya lagi.
	if err := e.app.SyncLeadChat(ctx, old); err == nil {
		t.Error("sinkron leads terhapus harus gagal")
	}
	if _, err := e.app.Store.GetLeadByPhone(ctx, delPhone); err == nil {
		t.Error("leads terbuat lagi")
	}
	// Chat-nya sendiri tetap tampil, dan pesan baru membuat leads baru.
	if !chatIDs(call)[delChat] {
		t.Error("chat ikut hilang")
	}
	if id := e.record(t, "baru", delChat, "halo lagi", time.Now().Unix()); id == 0 || id == lead {
		t.Errorf("leads baru = %d", id)
	}
}
