package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/waha"
)

// Auto balas: AI menjawab pesan yang baru masuk. Terpisah dari auto follow up.
//
// Satu baris auto_replies = satu rombongan pesan pelanggan yang dijawab sekali.
// auto_reply_seen memastikan satu pesan hanya masuk satu rombongan, dan indeks
// unik di bawah memastikan satu kontak hanya punya satu rombongan yang menunggu.
const autoReplySchema = `
CREATE TABLE IF NOT EXISTS auto_reply_numbers (
	server     TEXT NOT NULL,
	session    TEXT NOT NULL,
	enabled    INTEGER NOT NULL DEFAULT 0,
	auto       INTEGER NOT NULL DEFAULT 0, -- 1 = kirim otomatis, 0 = tinjau dulu
	persona_id INTEGER NOT NULL DEFAULT 0,
	audience   TEXT NOT NULL DEFAULT 'leads',
	delay_s    INTEGER NOT NULL,
	max_wait_s INTEGER NOT NULL,
	start_hour INTEGER NOT NULL DEFAULT 0,
	end_hour   INTEGER NOT NULL DEFAULT 24,
	PRIMARY KEY (server, session)
);

CREATE TABLE IF NOT EXISTS auto_replies (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	server     TEXT NOT NULL,
	session    TEXT NOT NULL,
	chat_id    TEXT NOT NULL,
	contact    TEXT NOT NULL, -- nomor telepon; chatId @lid selama nomornya belum diketahui
	lead_id    INTEGER REFERENCES leads(id) ON DELETE CASCADE,
	first_key  TEXT NOT NULL,
	first_ts   INTEGER NOT NULL,
	last_ts    INTEGER NOT NULL,
	messages   INTEGER NOT NULL DEFAULT 1,
	incoming   TEXT NOT NULL DEFAULT '',
	due_at     INTEGER NOT NULL,
	deadline   INTEGER NOT NULL, -- setelah ini pesan baru tidak lagi menunda balasan
	rev        INTEGER NOT NULL DEFAULT 0, -- naik tiap rombongannya berubah
	status     TEXT NOT NULL,
	reason     TEXT NOT NULL DEFAULT '',
	body       TEXT NOT NULL DEFAULT '',
	manual     INTEGER NOT NULL DEFAULT 0, -- 1 = disetujui admin
	handled    INTEGER NOT NULL DEFAULT 0, -- 1 = sudah ditangani CS
	persona    TEXT NOT NULL DEFAULT '',
	provider   TEXT NOT NULL DEFAULT '',
	model      TEXT NOT NULL DEFAULT '',
	tokens_in  INTEGER NOT NULL DEFAULT 0,
	tokens_out INTEGER NOT NULL DEFAULT 0,
	cost_usd   REAL,
	latency_ms INTEGER NOT NULL DEFAULT 0,
	error      TEXT NOT NULL DEFAULT '',
	sent_key   TEXT NOT NULL DEFAULT '',
	sent_at    INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	UNIQUE (server, session, first_key)
);
CREATE UNIQUE INDEX IF NOT EXISTS auto_replies_waiting ON auto_replies(server, session, contact) WHERE status = 'waiting';
CREATE INDEX IF NOT EXISTS auto_replies_status ON auto_replies(status, due_at);
CREATE INDEX IF NOT EXISTS auto_replies_contact ON auto_replies(server, session, contact, sent_at);
CREATE INDEX IF NOT EXISTS auto_replies_sent ON auto_replies(server, session, sent_at);

CREATE TABLE IF NOT EXISTS auto_reply_seen (
	server  TEXT NOT NULL,
	session TEXT NOT NULL,
	msg_key TEXT NOT NULL,
	ts      INTEGER NOT NULL,
	PRIMARY KEY (server, session, msg_key)
);

-- contact '' = seluruh nomor. until: 0 = tidak dijeda, -1 = sampai dilanjutkan.
CREATE TABLE IF NOT EXISTS auto_reply_pauses (
	server     TEXT NOT NULL,
	session    TEXT NOT NULL,
	contact    TEXT NOT NULL,
	until      INTEGER NOT NULL,
	reason     TEXT NOT NULL DEFAULT '',
	resumed_at INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY (server, session, contact)
);

-- Kiriman auto kirim dan auto follow up: pesan mesin, bukan CS yang mengambil alih.
CREATE TABLE IF NOT EXISTS machine_sends (
	server  TEXT NOT NULL,
	session TEXT NOT NULL,
	body    TEXT NOT NULL,
	msg_key TEXT NOT NULL DEFAULT '',
	sent_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS machine_sends_at ON machine_sends(server, session, sent_at);
CREATE INDEX IF NOT EXISTS messages_chat ON messages(server, session, chat_id, ts);

UPDATE auto_replies SET status = 'uncertain', reason = 'Server berhenti saat mengirim; cek chatnya.' WHERE status = 'sending';
UPDATE OR IGNORE auto_replies SET status = 'waiting', rev = rev + 1 WHERE status = 'writing';
UPDATE auto_replies SET status = 'handover', reason = 'Server berhenti saat AI menulis.' WHERE status = 'writing';
`

// migrateQuote menambah ID pesan yang dikutip. Balasan lama dikirim tanpa kutipan.
func migrateQuote(db *sql.DB) error {
	var have int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('auto_replies') WHERE name = 'quote_id'`).Scan(&have); err != nil || have > 0 {
		return err
	}
	_, err := db.Exec(`ALTER TABLE auto_replies ADD COLUMN quote_id TEXT NOT NULL DEFAULT ''`)
	return err
}

// ReplyKey: kunci pengaturan umum auto balas di tabel settings.
const ReplyKey = "autoreply"

// Status satu balasan.
const (
	ReplyWaiting   = "waiting"   // mengumpulkan pesan, menunggu jeda respons
	ReplyWriting   = "writing"   // AI sedang menulis
	ReplyReady     = "ready"     // siap dikirim otomatis
	ReplyReview    = "review"    // draft menunggu ditinjau
	ReplyApproved  = "approved"  // disetujui admin, menunggu dikirim
	ReplySending   = "sending"   // sedang dikirim
	ReplySent      = "sent"      // terkirim
	ReplyHandover  = "handover"  // harus dijawab orang
	ReplyDiscarded = "discarded" // tidak perlu dibalas
	ReplyUncertain = "uncertain" // hasil kirim tidak pasti
)

// Siapa yang dibalas.
const (
	AudienceLeads = "leads" // leads impor, atau yang berstatus minat/deal
	AudienceAll   = "semua" // siapa pun yang chat, termasuk chat pribadi
)

const replyOpen = `('waiting','writing','ready','review','approved')`

func replySetting(field, fallback string) string {
	return `COALESCE((SELECT json_extract(value, '$.` + field + `') FROM settings WHERE key = '` + ReplyKey + `'), ` + fallback + `)`
}

// PauseHuman: alasan jeda karena CS membalas sendiri.
const PauseHuman = "CS membalas sendiri."

// StartSend mencatat asal satu kiriman sebelum dikirim, supaya webhook yang
// datang lebih dulu pun langsung dikenali. contact = nomor tujuan, boleh kosong.
func (s *Store) StartSend(ctx context.Context, server, session, contact, body, source string, at time.Time) (int64, error) {
	r, err := s.db.ExecContext(ctx, `INSERT INTO machine_sends (server, session, contact, body, source, sent_at) VALUES (?, ?, ?, ?, ?, ?)`, server, session, contact, body, source, at.Unix())
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

// EndSend melengkapi ID pesannya. wahaID kosong = pasti tidak terkirim.
func (s *Store) EndSend(ctx context.Context, id int64, wahaID string) error {
	if wahaID == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM machine_sends WHERE rowid = ?`, id)
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE machine_sends SET msg_key = ? WHERE rowid = ?`, waha.MessageKey(wahaID), id)
	return err
}

// replyBlock: alasan pertama balasan j tidak boleh jalan, ” = boleh. Dipakai
// saat pesan masuk, sebelum bertanya ke AI, dan di perintah yang mengambil
// giliran kirim, supaya aturannya tidak pernah berbeda. Butuh @now.
var replyBlock = `(CASE
	WHEN ` + replySetting("enabled", "0") + ` != 1 THEN 'mati'
	WHEN COALESCE((SELECT n.enabled FROM auto_reply_numbers n WHERE n.server = j.server AND n.session = j.session), 0) = 0 THEN 'nomor_mati'
	WHEN EXISTS (SELECT 1 FROM auto_reply_pauses p WHERE p.server = j.server AND p.session = j.session AND p.contact = ''
		AND (p.until = -1 OR p.until > @now)) THEN 'nomor_dijeda'
	WHEN j.contact IN (SELECT phone FROM opt_outs WHERE review = 0) THEN 'stop'
	WHEN ` + testMode + ` AND j.contact NOT LIKE '%@%' AND NOT ` + testContact + ` THEN 'mode_tes'
	WHEN j.contact NOT LIKE '%@%' AND NOT ` + replyAudience + ` THEN 'bukan_leads'
	WHEN EXISTS (SELECT 1 FROM auto_reply_pauses p WHERE p.server = j.server AND p.session = j.session AND p.contact IN (j.contact, j.chat_id)
		AND (p.until = -1 OR p.until > @now)) THEN 'dijeda'
	WHEN ` + lastHumanAt + ` > 0 THEN 'cs'
	WHEN j.contact IN (SELECT phone FROM opt_outs) THEN 'cek_stop'
	ELSE '' END)`

// testMode: hanya nomor testing yang diproses. testContact: kontak j termasuk.
var (
	testMode    = `(` + replySetting("test_mode", "0") + ` = 1)`
	testContact = `(j.contact IN (SELECT t.value FROM settings, json_each(settings.value, '$.test_phones') t WHERE settings.key = '` + ReplyKey + `' AND t.value IS NOT NULL))`
)

var replyAudience = `((` + testMode + ` AND ` + testContact + `) OR EXISTS (SELECT 1 FROM auto_reply_numbers n WHERE n.server = j.server AND n.session = j.session AND n.audience = 'semua')
	OR EXISTS (SELECT 1 FROM leads l WHERE l.id = j.lead_id AND (l.source != 'whatsapp_masuk' OR l.status IN ('minat','deal'))))`

// lastHumanAt: waktu pesan terakhir yang pasti ditulis orang di chat ini, dalam
// masa jeda ambil alih dan setelah terakhir dilanjutkan. 0 = tidak ada.
// Pesan luar tanpa isi dilewati karena bisa berupa pemberitahuan sistem WhatsApp.
var lastHumanAt = lastOutAt(`m.message_source IN ` + humanSources + ` AND (m.body != '' OR m.message_source = 'manual_cs')`)

// unknownOut: ada pesan keluar yang pengirimnya tidak diketahui. Tidak menjeda,
// tapi balasannya ditinjau orang dulu.
var unknownOut = `(` + lastOutAt(`m.message_source = 'unknown' AND m.body != ''`) + ` > 0)`

// ReplyUnknown: alasan draft ditinjau walau modenya otomatis.
const ReplyUnknown = "Ada pesan keluar yang pengirimnya tidak diketahui, mungkin CS. Tinjau dulu; lanjutkan auto balas kontak ini kalau bukan CS."

func lastOutAt(cond string) string {
	return `COALESCE((SELECT MAX(m.ts) FROM messages m WHERE m.from_me = 1 AND m.server = j.server AND m.session = j.session
	AND (m.lead_id = j.lead_id OR m.chat_id IN (j.chat_id, j.contact || '@c.us', j.contact || '@s.whatsapp.net'))
	AND m.ts > @now - 60 * ` + replySetting("human_pause_minutes", "720") + `
	AND m.ts > COALESCE((SELECT p.resumed_at FROM auto_reply_pauses p WHERE p.server = j.server AND p.session = j.session AND p.contact = j.contact), 0)
	AND ` + cond + `), 0)`
}

// ReplyBlocks: arti kode penghalang untuk orang.
var ReplyBlocks = map[string]string{
	"mati":         "Auto balas dimatikan.",
	"nomor_mati":   "Auto balas di nomor ini mati.",
	"nomor_dijeda": "Auto balas di nomor ini dijeda.",
	"stop":         "Kontak minta tidak dihubungi lagi.",
	"cek_stop":     "Mungkin minta berhenti dihubungi. Baca chatnya, lalu putuskan di menu Kontak STOP.",
	"bukan_leads":  "Bukan leads; pengaturan nomor ini hanya membalas leads.",
	"dijeda":       "Auto balas untuk kontak ini dijeda.",
	"cs":           "CS baru saja membalas chat ini.",
	"mode_tes":     "Mode testing menyala; hanya nomor testing yang dibalas.",
	SkipLate:       "Pesannya baru sampai ke sistem lebih dari 5 menit setelah dikirim.",
}

// ---- Pengaturan nomor ----

type ReplyNumber struct {
	Server    string `json:"server"`
	Session   string `json:"session"`
	Enabled   bool   `json:"enabled"`
	Auto      bool   `json:"auto"`
	PersonaID int64  `json:"persona_id"`
	Audience  string `json:"audience"`
	// Delay: tunggu sekian detik setelah pesan terakhir. MaxWait: paling lama
	// menunggu sejak pesan pertama, walau pesannya terus berdatangan.
	Delay     int `json:"delay_seconds"`
	MaxWait   int `json:"max_wait_seconds"`
	StartHour int `json:"start_hour"`
	EndHour   int `json:"end_hour"`
}

func (s *Store) ReplyNumbers(ctx context.Context) ([]ReplyNumber, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT server, session, enabled, auto, persona_id, audience, delay_s, max_wait_s, start_hour, end_hour
		FROM auto_reply_numbers ORDER BY server, session`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReplyNumber{}
	for rows.Next() {
		var n ReplyNumber
		if err := rows.Scan(&n.Server, &n.Session, &n.Enabled, &n.Auto, &n.PersonaID, &n.Audience, &n.Delay, &n.MaxWait, &n.StartHour, &n.EndHour); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) SaveReplyNumber(ctx context.Context, n ReplyNumber) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO auto_reply_numbers (server, session, enabled, auto, persona_id, audience, delay_s, max_wait_s, start_hour, end_hour)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (server, session) DO UPDATE SET enabled=excluded.enabled, auto=excluded.auto, persona_id=excluded.persona_id, audience=excluded.audience,
			delay_s=excluded.delay_s, max_wait_s=excluded.max_wait_s, start_hour=excluded.start_hour, end_hour=excluded.end_hour`,
		n.Server, n.Session, n.Enabled, n.Auto, n.PersonaID, n.Audience, n.Delay, n.MaxWait, n.StartHour, n.EndHour)
	return err
}

// DeleteReplyNumber melupakan pengaturan nomor yang dihapus. session kosong =
// semua nomor di server itu. Yang belum terkirim diserahkan ke CS.
func (s *Store) DeleteReplyNumber(ctx context.Context, server, session string, now time.Time) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM auto_reply_numbers WHERE server = ? AND (? = '' OR session = ?)`, server, session, session); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM webhook_seen WHERE server = ? AND (? = '' OR session = ?)`, server, session, session); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE auto_replies SET status = 'handover', reason = 'Nomornya dihapus sebelum sempat membalas.', updated_at = ?
		WHERE status IN `+replyOpen+` AND server = ? AND (? = '' OR session = ?)`, now.Unix(), server, session, session)
	return err
}

// ---- Pesan masuk ----

// Incoming: satu pesan pelanggan yang mungkin perlu dibalas.
type Incoming struct {
	Server, Session, ChatID string
	Contact                 string // nomor, atau chatId @lid kalau belum diketahui
	LeadID                  int64  // 0 = belum ada
	WahaID, Body            string
	TS                      int64
}

func nullID(id int64) any {
	if id > 0 {
		return id
	}
	return nil
}

// blockOf menjalankan replyBlock untuk kontak yang belum punya baris balasan.
func blockOf(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, server, session, contact, chatID string, leadID int64, now time.Time) (string, error) {
	var why string
	err := q.QueryRowContext(ctx, `SELECT `+replyBlock+` FROM (SELECT @server AS server, @session AS session, @contact AS contact, @chat AS chat_id, @lead AS lead_id) j`,
		sql.Named("server", server), sql.Named("session", session), sql.Named("contact", contact), sql.Named("chat", chatID),
		sql.Named("lead", nullID(leadID)), sql.Named("now", now.Unix())).Scan(&why)
	return why, err
}

// ReplyBlocked: kode penghalang untuk satu kontak saat ini, "" = boleh dibalas.
func (s *Store) ReplyBlocked(ctx context.Context, server, session, contact string, leadID int64, now time.Time) (string, error) {
	return blockOf(ctx, s.db, server, session, contact, contact+"@c.us", leadID, now)
}

// QueueReply memasukkan pesan pelanggan ke rombongannya. Pesan beruntun
// digabung: tiap pesan mengulang jeda respons, paling lama sampai deadline.
// Mengembalikan kode penghalang kalau pesannya tidak akan dibalas.
func (s *Store) QueueReply(ctx context.Context, in Incoming, now time.Time) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	why, err := blockOf(ctx, tx, in.Server, in.Session, in.Contact, in.ChatID, in.LeadID, now)
	if err != nil {
		return "", err
	}
	if why == "stop" {
		// Permintaan berhenti membatalkan yang sudah disiapkan.
		if _, err := closeReplies(ctx, tx, in.Server, in.Session, in.Contact, in.ChatID, ReplyDiscarded, ReplyBlocks[why], now); err != nil {
			return "", err
		}
		return why, errors.Join(traceIncoming(ctx, tx, in, 0, why, now), tx.Commit())
	}
	if why == "cek_stop" {
		// Belum pasti minta berhenti: pesannya tidak boleh hilang, jadi orang yang menjawab.
		if err := handOver(ctx, tx, in, ReplyBlocks[why], now); err != nil {
			return "", err
		}
	}
	if why != "" {
		// Saat fiturnya mati, chat tidak dijejaki satu per satu.
		if why == "mati" || why == "nomor_mati" {
			return why, nil
		}
		return why, errors.Join(traceIncoming(ctx, tx, in, 0, why, now), tx.Commit())
	}
	r, err := tx.ExecContext(ctx, `INSERT INTO auto_reply_seen (server, session, msg_key, ts) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		in.Server, in.Session, waha.MessageKey(in.WahaID), now.Unix())
	if err != nil {
		return "", err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return "dobel", nil
	}
	var delay, maxWait int64
	if err := tx.QueryRowContext(ctx, `SELECT delay_s, max_wait_s FROM auto_reply_numbers WHERE server = ? AND session = ?`, in.Server, in.Session).Scan(&delay, &maxWait); err != nil {
		return "", err
	}
	// Draft yang belum dikirim tidak lagi menjawab pesan terbaru.
	first := in.TS
	var old sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT MIN(first_ts) FROM auto_replies WHERE server = ? AND session = ? AND (contact = ? OR chat_id = ?) AND status IN ('review','approved')`,
		in.Server, in.Session, in.Contact, in.ChatID).Scan(&old); err != nil {
		return "", err
	}
	if old.Valid {
		first = min(first, old.Int64)
		if _, err := tx.ExecContext(ctx, `UPDATE auto_replies SET status = 'discarded', reason = 'Kontak mengirim pesan lagi; balasannya ditulis ulang.', updated_at = ?
			WHERE server = ? AND session = ? AND (contact = ? OR chat_id = ?) AND status IN ('review','approved')`,
			now.Unix(), in.Server, in.Session, in.Contact, in.ChatID); err != nil {
			return "", err
		}
	}
	// Gabung ke yang masih menunggu, atau tarik kembali yang sedang ditulis. Yang
	// sudah lewat deadline dibiarkan selesai supaya kontak yang cerewet tetap
	// dijawab; pesan ini masuk rombongan berikutnya.
	var id int64
	err = tx.QueryRowContext(ctx, `UPDATE auto_replies SET status = 'waiting', rev = rev + 1, body = '', reason = '', messages = messages + 1,
			incoming = substr(incoming || char(10) || @body, 1, 2000), contact = @contact, chat_id = @chat, lead_id = COALESCE(@lead, lead_id),
			first_ts = MIN(first_ts, @first), last_ts = MAX(last_ts, @ts), quote_id = CASE WHEN @ts >= last_ts THEN @waha ELSE quote_id END, due_at = MIN(deadline, @now + @delay), updated_at = @now
		WHERE id = (SELECT id FROM auto_replies WHERE server = @server AND session = @session AND (contact = @contact OR chat_id = @chat)
			AND (status = 'waiting' OR (status IN ('writing','ready') AND deadline > @now)) ORDER BY status = 'waiting' DESC, contact = @contact DESC, id DESC LIMIT 1) RETURNING id`,
		sql.Named("waha", in.WahaID), sql.Named("body", in.Body), sql.Named("contact", in.Contact), sql.Named("chat", in.ChatID), sql.Named("lead", nullID(in.LeadID)), sql.Named("first", first),
		sql.Named("ts", in.TS), sql.Named("now", now.Unix()), sql.Named("delay", delay), sql.Named("server", in.Server), sql.Named("session", in.Session)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		r, err = tx.ExecContext(ctx, `INSERT INTO auto_replies (server, session, chat_id, contact, lead_id, first_key, first_ts, last_ts, incoming, due_at, deadline, status, created_at, updated_at, quote_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, substr(?, 1, 2000), ?, ?, 'waiting', ?, ?, ?)`,
			in.Server, in.Session, in.ChatID, in.Contact, nullID(in.LeadID), waha.MessageKey(in.WahaID), first, in.TS, in.Body,
			now.Unix()+min(delay, maxWait), now.Unix()+maxWait, now.Unix(), now.Unix(), in.WahaID)
		if err == nil {
			id, err = r.LastInsertId()
		}
	}
	if err != nil {
		return "", err
	}
	if err := traceIncoming(ctx, tx, in, id, "", now); err != nil {
		return "", err
	}
	return "", tx.Commit()
}

// handOver mencatat satu pesan langsung ke daftar yang perlu dijawab CS,
// menggantikan yang belum terkirim dan yang lebih lama dari kontak itu.
func handOver(ctx context.Context, tx *sql.Tx, in Incoming, reason string, now time.Time) error {
	if _, err := closeReplies(ctx, tx, in.Server, in.Session, in.Contact, in.ChatID, ReplyHandover, reason, now); err != nil {
		return err
	}
	r, err := tx.ExecContext(ctx, `INSERT INTO auto_replies (server, session, chat_id, contact, lead_id, first_key, first_ts, last_ts, incoming, due_at, deadline, status, reason, created_at, updated_at, quote_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, substr(?, 1, 2000), ?, ?, 'handover', ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		in.Server, in.Session, in.ChatID, in.Contact, nullID(in.LeadID), waha.MessageKey(in.WahaID), in.TS, in.TS, in.Body, now.Unix(), now.Unix(), reason, now.Unix(), now.Unix(), in.WahaID)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return nil // webhook yang sama datang lagi
	}
	id, err := r.LastInsertId()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE auto_replies SET handled = 1 WHERE status = 'handover' AND handled = 0 AND server = ? AND session = ? AND contact = ? AND id < ?`,
		in.Server, in.Session, in.Contact, id)
	return err
}

// traceIncoming mencatat tahap-tahap sampai antrean. why = kode penghalangnya.
func traceIncoming(ctx context.Context, q querier, in Incoming, id int64, why string, now time.Time) error {
	list := []Trace{{Stage: StageWebhook, Result: TraceOK}, {Stage: StageLead, Result: TraceOK}}
	switch {
	case strings.Contains(in.Contact, "@"):
		list[1] = Trace{Stage: StageLead, Result: TraceSkip, Reason: "Nomornya masih disembunyikan WhatsApp; dicari lagi sebelum dibalas."}
	case in.LeadID == 0:
		list[1] = Trace{Stage: StageLead, Result: TraceSkip, Reason: "Kontaknya belum jadi leads."}
	}
	if stage := StageOf(why); why == "" {
		list = append(list, Trace{Stage: StageEligible, Result: TraceOK}, Trace{Stage: StageHuman, Result: TraceOK})
	} else {
		if stage == StageHuman {
			list = append(list, Trace{Stage: StageEligible, Result: TraceOK})
		}
		list = append(list, Trace{Stage: stage, Result: TraceSkip, Reason: ReplyBlocks[why]})
	}
	for _, t := range list {
		t.ReplyID, t.TS = id, now.Unix()
		if err := addTrace(ctx, q, in.Server, in.Session, in.Contact, t); err != nil {
			return err
		}
	}
	return nil
}

type execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// closeReplies mengakhiri balasan yang belum dikirim. contact kosong = semua
// kontak di nomor itu; session kosong = semua nomor.
func closeReplies(ctx context.Context, q execer, server, session, contact, chatID, to, reason string, now time.Time) (int64, error) {
	r, err := q.ExecContext(ctx, `UPDATE auto_replies SET status = ?, reason = ?, updated_at = ? WHERE status IN `+replyOpen+`
		AND (? = '' OR (server = ? AND session = ?)) AND (? = '' OR contact = ? OR chat_id = ?)`,
		to, reason, now.Unix(), session, server, session, contact, contact, chatID)
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// CloseReplies: lihat closeReplies.
func (s *Store) CloseReplies(ctx context.Context, server, session, contact, to, reason string, now time.Time) error {
	_, err := closeReplies(ctx, s.db, server, session, contact, contact+"@c.us", to, reason, now)
	return err
}

// ---- Jeda dan ambil alih ----

type ReplyPause struct {
	Server  string `json:"server"`
	Session string `json:"session"`
	Contact string `json:"contact"` // kosong = seluruh nomor
	LeadID  int64  `json:"lead_id,omitempty"`
	Name    string `json:"name,omitempty"`
	Until   int64  `json:"until"` // -1 = sampai dilanjutkan
	Reason  string `json:"reason"`
}

// PauseReply menjeda satu kontak atau satu nomor (contact kosong) dan
// menyerahkan yang belum terkirim ke CS. until -1 = sampai dilanjutkan.
func (s *Store) PauseReply(ctx context.Context, server, session, contact string, until int64, reason string, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO auto_reply_pauses (server, session, contact, until, reason, updated_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (server, session, contact) DO UPDATE SET until = excluded.until, reason = excluded.reason, updated_at = excluded.updated_at`,
		server, session, contact, until, reason, now.Unix()); err != nil {
		return err
	}
	if _, err := closeReplies(ctx, tx, server, session, contact, contact+"@c.us", ReplyHandover, "Auto balas dijeda sebelum sempat membalas.", now); err != nil {
		return err
	}
	return tx.Commit()
}

// ResumeReply mengakhiri jeda. Pesan CS sebelum saat ini tidak lagi dihitung
// sebagai ambil alih.
func (s *Store) ResumeReply(ctx context.Context, server, session, contact string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO auto_reply_pauses (server, session, contact, until, resumed_at, updated_at) VALUES (?, ?, ?, 0, ?, ?)
		ON CONFLICT (server, session, contact) DO UPDATE SET until = 0, reason = '', resumed_at = excluded.resumed_at, updated_at = excluded.updated_at`,
		server, session, contact, now.Unix(), now.Unix())
	return err
}

func (s *Store) ReplyPauses(ctx context.Context, now time.Time) ([]ReplyPause, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.server, p.session, p.contact, COALESCE(l.id, 0), COALESCE(l.name, ''), p.until, p.reason
		FROM auto_reply_pauses p LEFT JOIN leads l ON l.phone = p.contact
		WHERE p.until = -1 OR p.until > ? ORDER BY p.contact != '', p.updated_at DESC`, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReplyPause{}
	for rows.Next() {
		var p ReplyPause
		if err := rows.Scan(&p.Server, &p.Session, &p.Contact, &p.LeadID, &p.Name, &p.Until, &p.Reason); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// HumanReplied mencatat bahwa kita (bukan auto balas) menulis di satu chat:
// yang menunggu CS dianggap ditangani, yang belum terkirim dibatalkan, dan
// kontaknya dijeda. false = tidak ada jeda baru (kiriman auto balas sendiri,
// pesan lama, bukan kontak auto balas, atau memang sudah dijeda).
func (s *Store) HumanReplied(ctx context.Context, wahaID string, contact string, leadID int64, m Message, now time.Time) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	key := waha.MessageKey(wahaID)
	args := []any{sql.Named("server", m.Server), sql.Named("session", m.Session), sql.Named("contact", contact), sql.Named("chat", m.ChatID),
		sql.Named("lead", nullID(leadID)), sql.Named("now", now.Unix()), sql.Named("key", key), sql.Named("body", m.Body), sql.Named("ts", m.TS)}
	phone := contact
	if strings.Contains(phone, "@") {
		phone = ""
	}
	m.Key = key
	src, err := classify(ctx, tx, phone, m)
	if err != nil {
		return false, err
	}
	if src == SourceAIReply {
		// Webhook-nya membuktikan pesannya terkirim, juga kalau jawaban WAHA tidak sampai.
		_, err := tx.ExecContext(ctx, `UPDATE auto_replies SET status = 'sent', reason = '', sent_key = @key, updated_at = @now
			WHERE status = 'uncertain' AND server = @server AND session = @session AND trim(body) = trim(@body)
			AND sent_at BETWEEN @ts - 600 AND @ts + 600`, args...)
		if err != nil {
			return false, err
		}
		return false, tx.Commit()
	}
	if src != SourceManualCS && src != SourceExternal {
		return false, nil // mesin atau template; unknown ditahan di FinishWrite dan ClaimSend
	}
	if _, err := tx.ExecContext(ctx, `UPDATE auto_replies SET handled = 1, updated_at = @now WHERE status IN ('handover','uncertain') AND handled = 0
		AND server = @server AND session = @session AND (contact = @contact OR chat_id = @chat) AND last_ts <= @ts`, args...); err != nil {
		return false, err
	}
	var paused, eligible bool
	var until, resumed int64
	err = tx.QueryRowContext(ctx, `SELECT @ts + 60 * `+replySetting("human_pause_minutes", "720")+`,
		COALESCE((SELECT resumed_at FROM auto_reply_pauses p WHERE p.server = @server AND p.session = @session AND p.contact = @contact), 0),
		EXISTS (SELECT 1 FROM auto_reply_pauses p WHERE p.server = @server AND p.session = @session AND p.contact = @contact AND (p.until = -1 OR p.until > @now)),
		`+replySetting("enabled", "0")+` = 1 AND EXISTS (SELECT 1 FROM auto_reply_numbers n WHERE n.server = @server AND n.session = @session AND n.enabled = 1)
			AND `+replyAudience+`
		FROM (SELECT @server AS server, @session AS session, @contact AS contact, @chat AS chat_id, @lead AS lead_id) j`, args...).Scan(&until, &resumed, &paused, &eligible)
	if err != nil {
		return false, err
	}
	if until <= now.Unix() || m.TS <= resumed {
		return false, tx.Commit()
	}
	if _, err := closeReplies(ctx, tx, m.Server, m.Session, contact, m.ChatID, ReplyDiscarded, "CS sudah membalas.", now); err != nil {
		return false, err
	}
	if !eligible || contact == "" {
		// Tetap tidak dibalas (lihat lastHumanAt), tapi chat pribadi tidak perlu masuk daftar jeda.
		return false, tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO auto_reply_pauses (server, session, contact, until, reason, updated_at) VALUES (@server, @session, @contact, @until, '`+PauseHuman+`', @now)
		ON CONFLICT (server, session, contact) DO UPDATE SET updated_at = @now,
			reason = CASE WHEN until = -1 OR until > excluded.until THEN reason ELSE excluded.reason END,
			until = CASE WHEN until = -1 THEN -1 ELSE MAX(until, excluded.until) END`,
		append(args, sql.Named("until", until))...); err != nil {
		return false, err
	}
	return !paused, tx.Commit()
}

// ---- Balasan ----

type Reply struct {
	ID       int64  `json:"id"`
	Server   string `json:"server"`
	Session  string `json:"session"`
	ChatID   string `json:"chat_id"`
	Contact  string `json:"phone"`
	LeadID   int64  `json:"lead_id,omitempty"`
	Name     string `json:"name"`
	FirstTS  int64  `json:"first_ts"`
	LastTS   int64  `json:"last_ts"`
	Messages int    `json:"messages"`
	Incoming string `json:"incoming"`
	DueAt    int64  `json:"due_at"`
	Rev      int64  `json:"-"`
	// QuoteID: ID WAHA pesan terakhir di rombongannya, untuk dikutip. Kosong = tidak diketahui.
	QuoteID   string   `json:"-"`
	Status    string   `json:"status"`
	Reason    string   `json:"reason,omitempty"`
	Body      string   `json:"body"`
	Manual    bool     `json:"manual"`
	Handled   bool     `json:"handled"`
	Persona   string   `json:"persona"`
	Provider  string   `json:"provider"`
	Model     string   `json:"model"`
	TokensIn  int      `json:"tokens_in"`
	TokensOut int      `json:"tokens_out"`
	CostUSD   *float64 `json:"cost_usd"` // null = harga token belum diisi
	LatencyMS int64    `json:"latency_ms"`
	Error     string   `json:"error,omitempty"`
	SentAt    int64    `json:"sent_at,omitempty"`
	CreatedAt int64    `json:"created_at"`
	UpdatedAt int64    `json:"updated_at"`
	// Trace: hanya diisi app.ReplyHistory.
	Trace []Trace `json:"trace,omitempty"`
}

const replyCols = `j.id, j.server, j.session, j.chat_id, j.contact, COALESCE(j.lead_id, 0), COALESCE((SELECT name FROM leads WHERE leads.id = j.lead_id), ''),
	j.first_ts, j.last_ts, j.messages, j.incoming, j.due_at, j.rev, j.status, j.reason, j.body, j.manual, j.handled, j.persona, j.provider, j.model,
	j.tokens_in, j.tokens_out, j.cost_usd, j.latency_ms, j.error, j.sent_at, j.created_at, j.updated_at, j.quote_id`

func scanReply(r interface{ Scan(...any) error }) (*Reply, error) {
	var j Reply
	err := r.Scan(&j.ID, &j.Server, &j.Session, &j.ChatID, &j.Contact, &j.LeadID, &j.Name, &j.FirstTS, &j.LastTS, &j.Messages, &j.Incoming, &j.DueAt, &j.Rev,
		&j.Status, &j.Reason, &j.Body, &j.Manual, &j.Handled, &j.Persona, &j.Provider, &j.Model, &j.TokensIn, &j.TokensOut, &j.CostUSD, &j.LatencyMS, &j.Error,
		&j.SentAt, &j.CreatedAt, &j.UpdatedAt, &j.QuoteID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &j, err
}

func (s *Store) queryReplies(ctx context.Context, tail string, args ...any) ([]Reply, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+replyCols+` FROM auto_replies j `+tail, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Reply{}
	for rows.Next() {
		j, err := scanReply(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

func (s *Store) GetReply(ctx context.Context, id int64) (*Reply, error) {
	return scanReply(s.db.QueryRowContext(ctx, `SELECT `+replyCols+` FROM auto_replies j WHERE j.id = ?`, id))
}

// OpenReplies: yang belum selesai, paling lama dulu.
func (s *Store) OpenReplies(ctx context.Context) ([]Reply, error) {
	return s.queryReplies(ctx, `WHERE j.status IN ('waiting','writing','ready','review','approved','sending') ORDER BY j.id LIMIT 200`)
}

// NeedsHuman: yang harus dijawab CS, terbaru dulu.
func (s *Store) NeedsHuman(ctx context.Context) ([]Reply, error) {
	return s.queryReplies(ctx, `WHERE j.status IN ('handover','uncertain') AND j.handled = 0 ORDER BY j.id DESC LIMIT 200`)
}

// ReplyFilter untuk riwayat; kosong = semua.
type ReplyFilter struct {
	Server, Session string
	LeadID          int64
	Before          int64 // id terakhir dari halaman sebelumnya
}

// ReplyHistory: yang sudah selesai, terbaru dulu.
func (s *Store) ReplyHistory(ctx context.Context, f ReplyFilter, limit int) ([]Reply, error) {
	return s.queryReplies(ctx, `WHERE j.status IN ('sent','handover','discarded','uncertain') AND (? = 0 OR j.id < ?) AND (? = 0 OR j.lead_id = ?)
		AND (? = '' OR j.session = ?) AND (? = '' OR j.server = ?) ORDER BY j.id DESC LIMIT ?`,
		f.Before, f.Before, f.LeadID, f.LeadID, f.Session, f.Session, f.Server, f.Server, limit)
}

// SettleReplies merapikan yang masih terbuka: STOP membatalkan, dan yang siap
// kirim kembali ke peninjauan kalau modenya bukan lagi kirim otomatis.
func (s *Store) SettleReplies(ctx context.Context, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE auto_replies SET status = 'discarded', reason = ?, updated_at = ? WHERE status IN `+replyOpen+` AND contact IN (SELECT phone FROM opt_outs WHERE review = 0)`,
		ReplyBlocks["stop"], now.Unix())
	if err != nil {
		return err
	}
	// Pekerjaan yang terhenti di tengah jalan (biasanya selesai dalam 2 menit).
	stuck := now.Add(-10 * time.Minute).Unix()
	if _, err := s.db.ExecContext(ctx, `UPDATE OR IGNORE auto_replies SET status = 'waiting', rev = rev + 1 WHERE status = 'writing' AND updated_at < ?`, stuck); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE auto_replies SET status = 'uncertain', reason = 'Pengiriman terhenti; cek chatnya.' WHERE status = 'sending' AND updated_at < ?`, stuck); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE auto_replies AS j SET status = 'review', reason = @why, updated_at = @now WHERE status = 'ready' AND `+unknownOut,
		sql.Named("why", ReplyUnknown), sql.Named("now", now.Unix())); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE auto_replies AS j SET status = 'review', reason = 'Mode sekarang Tinjau dulu.', updated_at = ? WHERE status = 'ready'
		AND EXISTS (SELECT 1 FROM auto_reply_numbers n WHERE n.server = j.server AND n.session = j.session AND n.auto = 0)`, now.Unix())
	return err
}

// ClaimWrite mengambil satu rombongan yang jedanya sudah lewat untuk ditulis AI.
// Satu kontak ditulis satu per satu. ErrNotFound = tidak ada.
func (s *Store) ClaimWrite(ctx context.Context, now time.Time) (*Reply, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `UPDATE auto_replies SET status = 'writing', updated_at = @now WHERE id = (
		SELECT j.id FROM auto_replies j WHERE j.status = 'waiting' AND j.due_at <= @now
			AND NOT EXISTS (SELECT 1 FROM auto_replies o WHERE o.server = j.server AND o.session = j.session AND o.contact = j.contact AND o.status IN ('writing','ready','sending'))
		ORDER BY j.due_at, j.id LIMIT 1) RETURNING id`, sql.Named("now", now.Unix())).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.GetReply(ctx, id)
}

// BlockReply: kode penghalang satu balasan sekarang, dan waktu pesan CS terakhir
// kalau itu sebabnya.
func (s *Store) BlockReply(ctx context.Context, id int64, now time.Time) (string, error) {
	var why string
	err := s.db.QueryRowContext(ctx, `SELECT `+replyBlock+` FROM auto_replies j WHERE j.id = @id`, sql.Named("id", id), sql.Named("now", now.Unix())).Scan(&why)
	return why, err
}

// ResolveReply mengisi nomor dan leads balasan yang tadinya hanya dikenal
// lewat @lid. false = sudah ada rombongan lain untuk nomor itu, dan yang ini
// digabung ke sana.
func (s *Store) ResolveReply(ctx context.Context, j *Reply, phone string, leadID int64, now time.Time) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	r, err := tx.ExecContext(ctx, `UPDATE auto_replies SET first_ts = MIN(first_ts, ?), quote_id = CASE WHEN ? > last_ts THEN ? ELSE quote_id END, last_ts = MAX(last_ts, ?), messages = messages + ?,
		incoming = substr(? || char(10) || incoming, 1, 2000) WHERE server = ? AND session = ? AND contact = ? AND status = 'waiting' AND id != ?`,
		j.FirstTS, j.LastTS, j.QuoteID, j.LastTS, j.Messages, j.Incoming, j.Server, j.Session, phone, j.ID)
	if err != nil {
		return false, err
	}
	if n, _ := r.RowsAffected(); n > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM auto_replies WHERE id = ?`, j.ID); err != nil {
			return false, err
		}
		return false, tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `UPDATE auto_replies SET contact = ?, lead_id = ? WHERE id = ?`, phone, nullID(leadID), j.ID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// RequeueReply mengembalikan balasan yang sedang ditulis ke antrean.
func (s *Store) RequeueReply(ctx context.Context, j *Reply, due time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE OR IGNORE auto_replies SET status = 'waiting', rev = rev + 1, due_at = ? WHERE id = ? AND rev = ? AND status = 'writing'`, due.Unix(), j.ID, j.Rev)
	return err
}

// FinishWrite menyimpan hasil penulisan: siap kirim atau draft (menurut mode
// nomornya saat ini), diserahkan ke CS, atau tidak dibalas. false = sudah
// berubah selagi AI menulis (pesan baru, ambil alih, dimatikan); hasilnya
// dibuang.
func (s *Store) FinishWrite(ctx context.Context, j *Reply, to, reason string, now time.Time) (bool, error) {
	status := `CASE WHEN @to != 'ready' THEN @to WHEN (SELECT ` + unknownOut + ` FROM auto_replies j WHERE j.id = auto_replies.id) THEN 'review'
		WHEN (SELECT auto FROM auto_reply_numbers n WHERE n.server = auto_replies.server AND n.session = auto_replies.session) = 1 THEN 'ready' ELSE 'review' END`
	done, err := s.changed(ctx, `UPDATE auto_replies SET status = `+status+`, reason = CASE WHEN @to = 'ready' AND (SELECT `+unknownOut+` FROM auto_replies j WHERE j.id = auto_replies.id) THEN @unknown ELSE @reason END,
		body = @body, persona = @persona, provider = @provider, model = @model, error = @error, updated_at = @now
		WHERE id = @id AND rev = @rev AND status = 'writing'`, sql.Named("to", to), sql.Named("reason", reason), sql.Named("unknown", ReplyUnknown), sql.Named("body", j.Body), sql.Named("persona", j.Persona),
		sql.Named("provider", j.Provider), sql.Named("model", j.Model), sql.Named("error", j.Error), sql.Named("now", now.Unix()), sql.Named("id", j.ID), sql.Named("rev", j.Rev))
	if err != nil || !done || to != ReplyHandover {
		return done, err
	}
	return done, s.supersede(ctx, j)
}

// supersede: hanya permintaan terbaru tiap kontak yang tampil di daftar CS.
func (s *Store) supersede(ctx context.Context, j *Reply) error {
	_, err := s.db.ExecContext(ctx, `UPDATE auto_replies SET handled = 1 WHERE status = 'handover' AND handled = 0 AND server = ? AND session = ? AND contact = ? AND id < ?`,
		j.Server, j.Session, j.Contact, j.ID)
	return err
}

// DropReply menghapus balasan yang sedang ditulis tanpa jejak: ternyata chat
// pribadi, jadi isinya tidak perlu disimpan di riwayat.
func (s *Store) DropReply(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM auto_replies WHERE id = ? AND status = 'writing'`, id)
	return err
}

// AddReplyUsage menambahkan pemakaian satu permintaan AI, juga kalau hasilnya
// kemudian dibuang.
func (s *Store) AddReplyUsage(ctx context.Context, id int64, u AIUsage) error {
	_, err := s.db.ExecContext(ctx, `UPDATE auto_replies SET tokens_in = tokens_in + ?, tokens_out = tokens_out + ?, latency_ms = latency_ms + ?,
		cost_usd = CASE WHEN ? IS NULL THEN cost_usd ELSE COALESCE(cost_usd, 0) + ? END WHERE id = ?`, u.TokensIn, u.TokensOut, u.Latency.Milliseconds(), u.Cost, u.Cost, id)
	return err
}

// SendableReplies: yang siap dikirim; yang disetujui orang dulu.
func (s *Store) SendableReplies(ctx context.Context) ([]Reply, error) {
	return s.queryReplies(ctx, `WHERE j.status IN ('ready','approved') ORDER BY j.manual DESC, j.id LIMIT 50`)
}

// ClaimSend mengambil giliran kirim. Semua syarat dicek dan statusnya diubah
// dalam satu perintah, jadi balasan yang baru saja dibatalkan, diambil alih CS,
// atau sudah diambil proses lain tidak mungkin terkirim. gap = jeda minimal
// antarbalasan di nomor yang sama.
func (s *Store) ClaimSend(ctx context.Context, id int64, gap time.Duration, now time.Time) (bool, error) {
	return s.changed(ctx, `UPDATE auto_replies AS j SET status = 'sending', reason = '', sent_at = @now, updated_at = @now
		WHERE j.id = @id AND j.contact NOT LIKE '%@%' AND (j.status = 'approved' OR (j.status = 'ready' AND NOT `+unknownOut+` AND
			EXISTS (SELECT 1 FROM auto_reply_numbers n WHERE n.server = j.server AND n.session = j.session AND n.auto = 1)))
		AND NOT EXISTS (SELECT 1 FROM auto_replies o WHERE o.server = j.server AND o.session = j.session AND o.id != j.id
			AND (o.status = 'sending' OR o.sent_at > @now - @gap))
		AND `+replyBlock+` = ''`,
		sql.Named("id", id), sql.Named("now", now.Unix()), sql.Named("gap", int64(gap/time.Second)))
}

// FinishSend mencatat hasil kirim. key = ID pesan dari WAHA, boleh kosong.
func (s *Store) FinishSend(ctx context.Context, id int64, to, reason, errText, wahaID string, now time.Time) error {
	key := ""
	if wahaID != "" {
		key = waha.MessageKey(wahaID)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE auto_replies SET status = ?, reason = ?, error = ?, sent_key = ?, updated_at = ?,
		sent_at = CASE WHEN ? = 'handover' THEN 0 ELSE sent_at END WHERE id = ? AND status = 'sending'`, to, reason, errText, key, now.Unix(), to, id)
	return err
}

// MoveReply mengubah status kalau belum berubah sejak dibaca.
func (s *Store) MoveReply(ctx context.Context, j *Reply, to, reason string, now time.Time) (bool, error) {
	done, err := s.changed(ctx, `UPDATE auto_replies SET status = ?, reason = ?, updated_at = ? WHERE id = ? AND status = ? AND rev = ?`, to, reason, now.Unix(), j.ID, j.Status, j.Rev)
	if err != nil || !done || to != ReplyHandover {
		return done, err
	}
	return done, s.supersede(ctx, j)
}

// ApproveReply menyetujui draft, atau teks yang tertahan di daftar CS. body
// kosong = isi tetap.
func (s *Store) ApproveReply(ctx context.Context, id int64, body string, now time.Time) (bool, error) {
	return s.changed(ctx, `UPDATE auto_replies SET status = 'approved', manual = 1, reason = '', body = CASE WHEN ? = '' THEN body ELSE ? END, updated_at = ?
		WHERE id = ? AND (status IN ('review','approved') OR (status = 'handover' AND handled = 0)) AND (body != '' OR ? != '')`, body, body, now.Unix(), id, body)
}

// DiscardReply membuang draft, atau menandai yang di daftar CS sudah ditangani.
func (s *Store) DiscardReply(ctx context.Context, id int64, now time.Time) (bool, error) {
	return s.changed(ctx, `UPDATE auto_replies SET handled = 1, updated_at = ?,
		reason = CASE WHEN status IN ('review','approved') THEN 'Dibuang admin.' ELSE reason END,
		status = CASE WHEN status IN ('review','approved') THEN 'discarded' ELSE status END
		WHERE id = ? AND (status IN ('review','approved') OR (status IN ('handover','uncertain') AND handled = 0))`, now.Unix(), id)
}

// StaleReplies: draft dan yang siap kirim, tapi pesan pelanggannya lebih lama
// dari batasnya. Yang baru saja disetujui orang selalu sempat dikirim, setua
// apa pun pesannya.
func (s *Store) StaleReplies(ctx context.Context, auto, draft time.Time) ([]Reply, error) {
	return s.queryReplies(ctx, `WHERE (j.status = 'ready' AND j.last_ts < ?) OR (j.status IN ('review','approved') AND j.last_ts < ? AND (j.status = 'review' OR j.updated_at < ?))`, auto.Unix(), draft.Unix(), auto.Unix())
}

// CountAutoReplies: balasan tanpa persetujuan orang ke satu kontak sejak waktu
// itu. contact kosong = semua kontak di nomor itu.
func (s *Store) CountAutoReplies(ctx context.Context, server, session, contact string, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM auto_replies WHERE server = ? AND session = ? AND (? = '' OR contact = ?)
		AND sent_at > ? AND (manual = 0 OR ? = '')`, server, session, contact, contact, since.Unix(), contact).Scan(&n)
	return n, err
}

// ChatMessages: pesan di satu chat yang belum tersambung ke leads mana pun.
func (s *Store) ChatMessages(ctx context.Context, server, session, chatID string) (map[string]Message, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, from_me, body, ts, message_source FROM messages WHERE server = ? AND session = ? AND chat_id = ? AND lead_id IS NULL`, server, session, chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Message{}
	for rows.Next() {
		m := Message{Server: server, Session: session, ChatID: chatID}
		var id string
		if err := rows.Scan(&id, &m.FromMe, &m.Body, &m.TS, &m.Source); err != nil {
			return nil, err
		}
		out[strings.TrimPrefix(id, server+"|"+session+"|")] = m
	}
	return out, rows.Err()
}

// PurgeReplies membuang catatan lama: ID pesan (hanya perlu selama pesannya
// masih bisa memicu balasan), jeda yang sudah lewat, dan riwayat.
func (s *Store) PurgeReplies(ctx context.Context, now time.Time, keep time.Duration) error {
	week := now.AddDate(0, 0, -7).Unix()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM auto_reply_seen WHERE ts < ?`, []any{now.AddDate(0, 0, -2).Unix()}},
		{`DELETE FROM auto_reply_skips WHERE ts < ?`, []any{now.AddDate(0, 0, -40).Unix()}},
		{`DELETE FROM auto_reply_trace WHERE ts < ?`, []any{now.AddDate(0, 0, -40).Unix()}},
		{`DELETE FROM machine_sends WHERE sent_at < ?`, []any{now.AddDate(0, 0, -40).Unix()}},
		{`DELETE FROM auto_reply_pauses WHERE until != -1 AND until < ? AND resumed_at < ?`, []any{week, now.AddDate(0, 0, -40).Unix()}},
		{`DELETE FROM auto_replies WHERE status NOT IN ` + replyOpen + ` AND status != 'sending' AND updated_at < ?`, []any{now.Add(-keep).Unix()}},
	} {
		if _, err := s.db.ExecContext(ctx, q.sql, q.args...); err != nil {
			return fmt.Errorf("bersihkan auto balas: %w", err)
		}
	}
	return nil
}

// ReplyContactBlocks: semua penghalang dari sisi kontak (STOP, bukan leads,
// dijeda, CS baru membalas), terlepas dari nomornya menyala atau tidak. Untuk
// simulasi.
func (s *Store) ReplyContactBlocks(ctx context.Context, n ReplyNumber, l *Lead, now time.Time) ([]string, error) {
	out := []string{}
	var stop, check, leads, tests, paused, human, number bool
	err := s.db.QueryRowContext(ctx, `SELECT j.contact IN (SELECT phone FROM opt_outs WHERE review = 0), j.contact IN (SELECT phone FROM opt_outs WHERE review = 1),
		@audience = 'semua' OR (`+testMode+` AND `+testContact+`) OR EXISTS (SELECT 1 FROM leads l WHERE l.id = j.lead_id AND (l.source != 'whatsapp_masuk' OR l.status IN ('minat','deal'))),
		`+testMode+` AND NOT `+testContact+`,
		EXISTS (SELECT 1 FROM auto_reply_pauses p WHERE p.server = j.server AND p.session = j.session AND p.contact = j.contact AND (p.until = -1 OR p.until > @now)),
		`+lastHumanAt+` > 0,
		EXISTS (SELECT 1 FROM auto_reply_pauses p WHERE p.server = j.server AND p.session = j.session AND p.contact = '' AND (p.until = -1 OR p.until > @now))
		FROM (SELECT @server AS server, @session AS session, @contact AS contact, @contact || '@c.us' AS chat_id, @lead AS lead_id) j`,
		sql.Named("audience", n.Audience), sql.Named("server", n.Server), sql.Named("session", n.Session), sql.Named("contact", l.Phone),
		sql.Named("lead", l.ID), sql.Named("now", now.Unix())).Scan(&stop, &check, &leads, &tests, &paused, &human, &number)
	for _, b := range []struct {
		on   bool
		code string
	}{{number, "nomor_dijeda"}, {paused, "dijeda"}, {human && !paused, "cs"}, {stop, "stop"}, {check, "cek_stop"}, {tests, "mode_tes"}, {!leads && !tests, "bukan_leads"}} {
		if b.on {
			out = append(out, b.code)
		}
	}
	return out, err
}
