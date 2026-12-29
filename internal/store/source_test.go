package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// Database dari versi sebelum message_source: asalnya diisi dari bukti yang ada.
func TestMigrasiAsalPesan(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lama.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`ALTER TABLE messages DROP COLUMN message_source`)
	exec(`ALTER TABLE machine_sends DROP COLUMN source`)
	exec(`ALTER TABLE machine_sends DROP COLUMN contact`)
	exec(`INSERT INTO leads (id, phone, name, status, created_at, updated_at) VALUES (7, '6281', 'Rina', 'membalas', 1, 1)`)
	exec(`INSERT INTO templates (name, body, created_at, updated_at) VALUES ('UJI A', 'Halo Kak {nama}, kami dari bimbel, ada yang bisa dibantu?', 1, 1)`)
	exec(`INSERT INTO machine_sends (server, session, body, msg_key, sent_at) VALUES ('s', 'n', 'kiriman rotator', 'ROT', ?), ('s', 'n', 'follow up lama', 'FU', ?)`, now-5000, now-4000)
	exec(`INSERT INTO followups (lead_id, anchor, step, body, status, created_at, updated_at) VALUES (7, 1, 1, 'follow up lama', 'sent', 1, 1)`)
	exec(`INSERT INTO auto_replies (server, session, chat_id, contact, lead_id, first_key, first_ts, last_ts, due_at, deadline, status, body, sent_key, sent_at, created_at, updated_at)
		VALUES ('s', 'n', '6281@c.us', '6281', 7, 'K', 1, 1, 1, 1, 'sent', 'balasan AI', 'AI', ?, 1, 1)`, now-3000)
	want := map[string]string{}
	msg := func(key, body, source string, ts int64) {
		want[key] = source
		exec(`INSERT INTO messages (id, lead_id, server, session, chat_id, from_me, body, ts, msg_key) VALUES (?, 7, 's', 'n', '6281@c.us', ?, ?, ?, ?)`, "s|n|"+key, source != "", body, ts, key)
	}
	event := func(source, detail string, ts int64) {
		exec(`INSERT INTO events (ts, day, kind, source, ok, lead_id, server, session, detail) VALUES (?, '', 'send', ?, 1, 7, 's', 'n', ?)`, ts, source, detail)
	}
	msg("ROT", "kiriman rotator", SourceAutoSend, now-5000)
	msg("FU", "follow up lama", SourceFollowUp, now-4000)
	msg("AI", "balasan AI", SourceAIReply, now-3000)
	msg("TPL", "Halo Kak Rina, kami dari bimbel, ada yang bisa dibantu?", SourceTemplate, now-2000)
	event(SourceManual, "terkirim", now-2000)
	msg("CS", "saya bantu ya", SourceManualCS, now-1500)
	event(SourceManual, "terkirim", now-1500)
	msg("AUTO", "sebelum machine_sends ada", SourceAutoSend, now-1000)
	event(SourceAuto, "terkirim", now-1000)
	msg("X", "entah siapa", SourceUnknown, now-500)
	msg("IN", "pesan pelanggan", "", now-400)
	msg("TUA", "lebih dari sebulan", SourceUnknown, now-40*86400)
	s.Close()

	for range 2 { // dibuka dua kali: migrasinya tidak mengulang
		if s, err = Open(path); err != nil {
			t.Fatal(err)
		}
		for key, src := range want {
			var got string
			if err := s.db.QueryRowContext(context.Background(), `SELECT message_source FROM messages WHERE msg_key = ?`, key).Scan(&got); err != nil || got != src {
				t.Errorf("%s: %q, harusnya %q (%v)", key, got, src, err)
			}
		}
		s.Close()
	}
}

// Kiriman yang dulu tercatat dua kali dirapikan saat database dibuka.
func TestRapikanPesanDobel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dobel.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DELETE FROM settings`); err != nil { // seperti database sebelum versi ini
		t.Fatal(err)
	}
	add := func(key, body, source string, ts int64) {
		t.Helper()
		if _, err := s.db.Exec(`INSERT INTO messages (id, server, session, chat_id, from_me, body, ts, msg_key, message_source) VALUES (?, 's', 'n', '6281@c.us', 1, ?, ?, ?, ?)`, "s|n|"+key, body, ts, key, source); err != nil {
			t.Fatal(err)
		}
	}
	add("lokal-1", "halo", SourceAIReply, 1000)
	add("ASLI1", "halo", SourceUnknown, 1002)
	add("lokal-2", "halo", SourceAIReply, 1005) // hanya satu pasangan: yang ini tetap
	add("lokal-3", "tanpa pasangan", SourceManualCS, 1000)
	add("lokal-4", "beda hari", SourceManualCS, 1000)
	add("ASLI4", "beda hari", SourceUnknown, 90000)
	s.Close()
	for range 2 { // dibuka lagi tidak mengubah apa pun
		if s, err = Open(path); err != nil {
			t.Fatal(err)
		}
		rows, err := s.db.Query(`SELECT msg_key, message_source FROM messages ORDER BY msg_key`)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for rows.Next() {
			var k, src string
			if err := rows.Scan(&k, &src); err != nil {
				t.Fatal(err)
			}
			got[k] = src
		}
		rows.Close()
		if len(got) != 5 || got["ASLI1"] != SourceAIReply || got["lokal-1"] != "" || got["lokal-2"] == "" || got["lokal-3"] == "" || got["lokal-4"] == "" {
			t.Fatalf("%v", got)
		}
		s.Close()
	}
}

// Balasan yang sedang menunggu saat versi ini dipasang tetap ada, tanpa kutipan.
func TestMigrasiKutipan(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kutip.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`ALTER TABLE auto_replies DROP COLUMN quote_id`,
		`INSERT INTO auto_replies (server, session, chat_id, contact, first_key, first_ts, last_ts, due_at, deadline, status, created_at, updated_at) VALUES ('s', 'n', '6281@c.us', '6281', 'K', 1, 1, 1, 1, 'waiting', 1, 1)`} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if j, err := s.GetReply(context.Background(), 1); err != nil || j.QuoteID != "" || j.Status != ReplyWaiting {
		t.Fatalf("%+v %v", j, err)
	}
}
