package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

const (
	stopPhone = "6281111"
	stopChat  = "6281111@c.us"
)

func stopMsg(chatID, body string, ts int64) Message {
	return Message{Server: "vps1", Session: "nomor1", ChatID: chatID, Body: body, TS: ts}
}

// isOpen: leads ini masih boleh dihubungi, menurut syarat STOP yang dipakai
// semua kiriman.
func isOpen(t *testing.T, s *Store, phone string) bool {
	t.Helper()
	var ok bool
	if err := s.db.QueryRowContext(context.Background(), `SELECT EXISTS (SELECT 1 FROM leads WHERE phone = ? AND status = 'membalas' AND `+notOptedOut+`)`, phone).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestStopTetapSetelahHapusChat(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "t.db"))
	record(t, s, "a", stopPhone, stopMsg(stopChat, "STOP ya kak", 100))
	record(t, s, "b", "6282222", stopMsg("6282222@c.us", "boleh, berapa?", 100))
	if isOpen(t, s, stopPhone) || !isOpen(t, s, "6282222") {
		t.Fatal("sebelum hapus: hanya yang STOP yang tidak ikut")
	}
	if err := s.DeleteChat(ctx, "vps1", "nomor1", stopChat, stopPhone, time.Unix(200, 0)); err != nil {
		t.Fatal(err)
	}
	if isOpen(t, s, stopPhone) {
		t.Error("leads STOP muncul lagi setelah chatnya dihapus")
	}
	record(t, s, "c", stopPhone, stopMsg(stopChat, "halo", 300))
	if isOpen(t, s, stopPhone) {
		t.Error("leads STOP muncul lagi setelah pesan baru")
	}
}

func TestStopTetapSetelahHapusLeads(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "t.db"))
	l := record(t, s, "a", stopPhone, stopMsg(stopChat, "🙏 Stop", 100))
	if n, err := s.DeleteLeads(ctx, []int64{l.ID}); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if _, err := s.ImportLeads(ctx, []Lead{{Phone: stopPhone, Draft: "Halo"}, {Phone: "6282222", Draft: "Halo"}}); err != nil {
		t.Fatal(err)
	}

	if n, _ := s.CountQueued(ctx); n != 1 {
		t.Errorf("antrian = %d, mau 1", n)
	}
	next, err := s.NextQueued(ctx, "vps1", "nomor1", nil)
	if err != nil || next.Phone != "6282222" {
		t.Errorf("berikutnya di antrian: %+v %v", next, err)
	}
	cands, err := s.QueueCandidates(ctx, DraftTarget{})
	if err != nil || len(cands) != 1 || cands[0].Phone != "6282222" {
		t.Errorf("calon antrian: %+v %v", cands, err)
	}

	// Alasannya terlihat, dan pesan auto kirim tidak bisa dipasang lewat jalan lain.
	l, err = s.GetLeadByPhone(ctx, stopPhone)
	if err != nil {
		t.Fatal(err)
	}
	if l.Draft != "" || l.AutoError == "" {
		t.Errorf("leads STOP yang diimpor lagi: %+v", l)
	}
	draft := "Halo lagi"
	if _, err := s.UpdateLead(ctx, l.ID, LeadUpdate{Draft: &draft}); err == nil {
		t.Error("draft untuk nomor STOP harus ditolak")
	}
	if n, _ := s.SetDrafts(ctx, map[int64]string{l.ID: draft}); n != 0 {
		t.Error("SetDrafts mengisi nomor STOP")
	}
	if r, _ := s.ImportLeads(ctx, []Lead{{Phone: stopPhone, Draft: draft}}); r.Updated != 0 {
		t.Error("impor kedua mengisi draft nomor STOP")
	}
	name := "Bu Sari"
	if l, err = s.UpdateLead(ctx, l.ID, LeadUpdate{Name: &name}); err != nil || l.AutoError == "" {
		t.Errorf("ubah nama: %+v %v", l, err)
	}
}

// STOP dari @lid yang nomornya baru diketahui saat chatnya dihapus.
func TestStopLidSaatHapusChat(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "t.db"))
	record(t, s, "a", "", stopMsg("99@lid", "STOP", 100))
	if err := s.DeleteChat(ctx, "vps1", "nomor1", "99@lid", stopPhone, time.Unix(200, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportLeads(ctx, []Lead{{Phone: stopPhone, Draft: "Halo"}}); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.CountQueued(ctx); n != 0 {
		t.Error("nomor STOP masuk antrian")
	}
}

func TestBukanStop(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "t.db"))
	m := stopMsg(stopChat, "STOP dulu promonya", 100)
	m.FromMe = true // pesan kita sendiri
	record(t, s, "a", stopPhone, m)
	l := record(t, s, "b", "6282222", stopMsg("6282222@c.us", "jangan stop dulu", 100))
	if !isOpen(t, s, "6282222") {
		t.Error("bukan STOP, harus tetap terbuka")
	}
	if _, err := s.DeleteLeads(ctx, []int64{l.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportLeads(ctx, []Lead{{Phone: "6282222", Draft: "Halo"}}); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.CountQueued(ctx); n != 1 {
		t.Errorf("antrian = %d, mau 1", n)
	}
}

// Database lama: STOP yang sudah tercatat ikut dipindahkan saat dibuka.
func TestMigrasiStop(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	s := open(t, path)
	l := record(t, s, "a", stopPhone, stopMsg("77@lid", "Stop", 100)) // nomor hanya diketahui dari leads
	record(t, s, "b", "6283333", stopMsg("6283333@c.us", "oke", 100))
	s.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP TABLE IF EXISTS opt_outs`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	s = open(t, path)
	if _, err := s.DeleteLeads(ctx, []int64{l.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportLeads(ctx, []Lead{{Phone: stopPhone, Draft: "Halo"}}); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.CountQueued(ctx); n != 0 || !isOpen(t, s, "6283333") {
		t.Errorf("setelah migrasi: antrian %d", n)
	}
}

func TestIsOptOut(t *testing.T) {
	for body, want := range map[string]bool{
		"STOP": true, "stop ya kak": true, "Tolong jangan chat saya lagi": true, "jangan hubungi nomor ini lagi": true, "ga usah wa lagi": true,
		"berhenti kirim promo": true, "hapus nomor saya": true, "Unsubscribe": true, "tidak perlu menghubungi saya lagi": true,
		"jangan lupa chat lagi ya": false, "jangan kirim sekarang, nanti saja": false, "nanti chat lagi ya kak": false,
		"anak saya berhenti les": false, "hapus pesan tadi ya": false, "boleh kirim lagi brosurnya?": false, "bus stop dekat mana?": false,
	} {
		if IsOptOut(body) != want {
			t.Errorf("%q harusnya %v", body, want)
		}
	}
}

func TestIsStop(t *testing.T) {
	for body, want := range map[string]bool{"STOP": true, "Stop 🙏": true, "  stop ya kak": true, "STOP...\n🙏": true,
		"non stop": false, "stopwatch": false, "jangan stop dulu": false} {
		if IsStop(body) != want {
			t.Errorf("IsStop(%q) != %v", body, want)
		}
	}
}

// Fitur rekap grup sudah dihapus. Database lama yang masih menyalakannya harus
// tetap terbuka, dan catatan lamanya dibiarkan.
func TestDatabaseLamaDenganRekap(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	s := open(t, path)
	if _, err := s.db.Exec(`CREATE TABLE recap_log (id INTEGER PRIMARY KEY, ts INTEGER NOT NULL, body TEXT NOT NULL); INSERT INTO recap_log (ts, body) VALUES (1, 'lama')`); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, "recap", map[string]any{"enabled": true, "chat_ids": []string{"1@g.us"}}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = open(t, path)
	if _, err := s.PurgeEvents(ctx, time.Now(), 120); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM recap_log`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("catatan lama: %d %v", n, err)
	}
}
