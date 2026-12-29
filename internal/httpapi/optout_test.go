package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/store"
)

// Kalimat yang mirip minta berhenti: AI tidak menjawab, CS yang diminta, dan
// setelah diizinkan AI menjawab pesan berikutnya.
func TestMungkinStopDiserahkanKeCS(t *testing.T) {
	re := setupReply(t, true)
	const body = "Gak usah kirim brosur lagi kak, saya mau daftar"
	re.in(t, "A", body)
	re.in(t, "A", body) // webhook berulang
	re.tick(30 * time.Second)
	re.wantSent(t, 0)
	st := re.state(t)
	if len(st.NeedsHuman) != 1 || st.NeedsHuman[0].Incoming != body || st.NeedsHuman[0].Reason != store.ReplyBlocks["cek_stop"] || re.asked() != 0 {
		t.Fatalf("harus masuk daftar CS tanpa bertanya ke AI: %+v", st.NeedsHuman)
	}

	var list struct{ Entries []store.OptOutEntry }
	if code := re.call("GET", "/api/opt-outs", nil, &list); code != 200 || len(list.Entries) != 1 || !list.Entries[0].Review || list.Entries[0].LeadID != re.lead.ID {
		t.Fatalf("daftar: %d %+v", code, list)
	}
	path := "/api/opt-outs/" + re.lead.Phone
	if code := re.call("POST", path+"/allow", nil, nil); code != 204 {
		t.Fatalf("izinkan: %d", code)
	}
	if code := re.call("POST", path+"/allow", nil, nil); code != 404 {
		t.Fatalf("izinkan dua kali: %d", code)
	}
	re.now = re.now.Add(time.Minute)
	re.in(t, "B", "biayanya berapa ya?")
	re.tick(30 * time.Second)
	re.wantSent(t, 1)

	// STOP yang jelas tetap langsung berlaku setelah pernah diizinkan.
	re.now = re.now.Add(time.Minute)
	re.in(t, "C", "stop ya kak")
	re.tick(30 * time.Second)
	re.wantSent(t, 1)
	if e, err := re.app.Store.OptOutOf(context.Background(), re.lead.Phone); err != nil || e == nil || e.Review {
		t.Fatalf("STOP: %+v %v", e, err)
	}
}

// Persona yang sedang dipakai mode otomatis hanya bisa diubah dengan kode.
func TestMCPPersonaOtomatisButuhKode(t *testing.T) {
	re := setupReply(t, true)
	ctx := context.Background()
	p, err := re.app.Store.GetPersona(ctx, re.persona)
	if err != nil {
		t.Fatal(err)
	}
	now := func() string {
		cur, err := re.app.Store.GetPersona(ctx, re.persona)
		if err != nil {
			t.Fatal(err)
		}
		return cur.Instructions
	}
	args := map[string]any{"name": p.Name, "instructions": "Isi baru", "confirm": true}
	var prev struct {
		Tersimpan   bool
		ConfirmCode string `json:"confirm_code"`
	}
	if s, isErr := re.mcp(t, "save_persona", args, &prev); isErr || prev.Tersimpan || prev.ConfirmCode == "" || now() != p.Instructions || !strings.Contains(s, "TANPA ditinjau") {
		t.Fatalf("confirm saja tidak cukup: %s", s)
	}
	args["confirm_code"], args["instructions"] = prev.ConfirmCode, "Isi lain"
	if s, isErr := re.mcp(t, "save_persona", args, nil); !isErr || now() != p.Instructions {
		t.Fatalf("kode untuk isi lain harus ditolak: %s", s)
	}
	delete(args, "confirm_code")
	if s, isErr := re.mcp(t, "save_persona", args, &prev); isErr {
		t.Fatal(s)
	}
	args["confirm_code"] = prev.ConfirmCode
	if s, isErr := re.mcp(t, "save_persona", args, nil); isErr || now() != "Isi lain" {
		t.Fatalf("dengan kode: %s", s)
	}
	// Mode tinjau dulu: cukup confirm seperti biasa.
	re.put(t, 200, map[string]any{"number": re.number(map[string]any{"auto": false})})
	if s, isErr := re.mcp(t, "save_persona", map[string]any{"name": p.Name, "instructions": "Isi draft", "confirm": true}, nil); isErr || now() != "Isi draft" {
		t.Fatalf("mode tinjau: %s", s)
	}
}
