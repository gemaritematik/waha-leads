package httpapi

import (
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/app"
)

func TestPemegangPercakapan(t *testing.T) {
	re := setupReply(t, true)
	ref := map[string]any{"server": "vps1", "session": "nomor1", "lead_id": re.lead.ID}
	get := func() app.Handler {
		t.Helper()
		var out struct{ Handlers []app.Handler }
		if code := re.call("POST", "/api/handlers", map[string]any{"items": []any{ref, map[string]any{"lead_id": 999}}}, &out); code != 200 || len(out.Handlers) != 1 {
			t.Fatalf("%d %+v", code, out)
		}
		return out.Handlers[0]
	}
	assign := func(to string) (r app.AssignResult) {
		t.Helper()
		if code := re.call("POST", "/api/handlers/assign", map[string]any{"to": to, "items": []any{ref}}, &r); code != 200 {
			t.Fatalf("serahkan ke %s: %d", to, code)
		}
		return r
	}
	if h := get(); h.Handler != "ai" || !h.CanAssign || !h.Auto {
		t.Fatalf("awal: %+v", h)
	}
	// CS memegang: AI diam sampai diserahkan lagi.
	if r := assign("cs"); r.Updated != 1 {
		t.Fatalf("%+v", r)
	}
	if h := get(); h.Handler != "cs" || h.Until != -1 {
		t.Fatalf("CS: %+v", h)
	}
	re.in(t, "A", "Halo")
	re.tick(30 * time.Second)
	re.wantSent(t, 0)
	assign("ai")
	re.now = re.now.Add(time.Minute)
	re.in(t, "B", "Masih ada?")
	re.tick(30 * time.Second)
	re.wantSent(t, 1)

	// CS membalas sendiri: pemegangnya pindah sendiri, dengan batas waktu.
	re.now = re.now.Add(time.Minute)
	re.out(t, "CS", "Saya bantu ya")
	if h := get(); h.Handler != "cs" || h.Until <= re.now.Unix() || !h.CanAssign {
		t.Fatalf("ambil alih: %+v", h)
	}
	if assign("ai"); get().Handler != "ai" {
		t.Fatal("harus kembali ke AI")
	}

	// AI tidak tahu jawabannya: tetap AI, tapi ditandai perlu CS.
	re.now = re.now.Add(time.Minute)
	re.say(answer("", map[string]any{"can_answer": false}))
	re.in(t, "C", "Berapa harganya?")
	re.tick(30 * time.Second)
	if h := get(); h.Handler != "ai" || !h.NeedsHuman {
		t.Fatalf("perlu CS: %+v", h)
	}

	// STOP: tidak bisa diserahkan ke AI.
	re.now = re.now.Add(time.Minute)
	re.in(t, "D", "STOP")
	if r := assign("ai"); r.Updated != 0 || r.Skipped != 1 {
		t.Fatalf("STOP: %+v", r)
	}
	if h := get(); h.Handler != "cs" || h.CanAssign || h.Reason == "" {
		t.Fatalf("STOP: %+v", h)
	}
	for _, body := range []map[string]any{{"to": "robot", "items": []any{ref}}, {"to": "ai", "items": []any{}}} {
		if code := re.call("POST", "/api/handlers/assign", body, nil); code != 400 {
			t.Errorf("%v: %d", body, code)
		}
	}
	re.wantSent(t, 1)
}
