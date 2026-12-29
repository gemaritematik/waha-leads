package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Data untuk monitoring: kapan webhook terakhir masuk, kenapa pesan tidak
// dibalas, dan isi antrean. Tidak menyimpan isi pesan.
const monitorSchema = `
CREATE TABLE IF NOT EXISTS webhook_seen (
	server           TEXT NOT NULL,
	session          TEXT NOT NULL,
	last_at          INTEGER NOT NULL DEFAULT 0,
	last_customer_at INTEGER NOT NULL DEFAULT 0,
	last_error_at    INTEGER NOT NULL DEFAULT 0,
	last_error       TEXT NOT NULL DEFAULT '',
	day              TEXT NOT NULL DEFAULT '',
	today            INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (server, session)
);

-- Alasan terakhir auto balas melewati pesan satu kontak.
CREATE TABLE IF NOT EXISTS auto_reply_skips (
	server  TEXT NOT NULL,
	session TEXT NOT NULL,
	contact TEXT NOT NULL,
	reason  TEXT NOT NULL,
	ts      INTEGER NOT NULL,
	PRIMARY KEY (server, session, contact)
);
CREATE INDEX IF NOT EXISTS auto_reply_skips_ts ON auto_reply_skips(ts);
`

// WebhookSeen: jejak webhook satu nomor. Waktu 0 = belum pernah.
type WebhookSeen struct {
	Server         string `json:"server"`
	Session        string `json:"session"`
	LastAt         int64  `json:"last_at"`
	LastCustomerAt int64  `json:"last_customer_message_at"`
	LastErrorAt    int64  `json:"last_error_at"`
	LastError      string `json:"last_error,omitempty"`
	Today          int    `json:"events_today"`
}

// SawWebhook mencatat satu webhook. customer = pesan pribadi dari pelanggan.
func (s *Store) SawWebhook(ctx context.Context, server, session string, customer bool, errText string, now time.Time) error {
	ts, day := now.Unix(), Day(now)
	var cust, errAt int64
	if customer {
		cust = ts
	}
	if errText != "" {
		errAt = ts
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO webhook_seen (server, session, last_at, last_customer_at, last_error_at, last_error, day, today) VALUES (?, ?, ?, ?, ?, ?, ?, 1)
		ON CONFLICT (server, session) DO UPDATE SET last_at = MAX(last_at, excluded.last_at), last_customer_at = MAX(last_customer_at, excluded.last_customer_at),
			last_error_at = MAX(last_error_at, excluded.last_error_at), last_error = CASE WHEN excluded.last_error != '' THEN excluded.last_error ELSE last_error END,
			today = CASE WHEN day = excluded.day THEN today + 1 ELSE 1 END, day = excluded.day`,
		server, session, ts, cust, errAt, errText, day)
	return err
}

func (s *Store) WebhooksSeen(ctx context.Context, now time.Time) (map[Account]WebhookSeen, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT server, session, last_at, last_customer_at, last_error_at, last_error, CASE WHEN day = ? THEN today ELSE 0 END FROM webhook_seen`, Day(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[Account]WebhookSeen{}
	for rows.Next() {
		var w WebhookSeen
		if err := rows.Scan(&w.Server, &w.Session, &w.LastAt, &w.LastCustomerAt, &w.LastErrorAt, &w.LastError, &w.Today); err != nil {
			return nil, err
		}
		out[Account{Server: w.Server, Session: w.Session}] = w
	}
	return out, rows.Err()
}

// SkipLate: pesannya sampai terlambat; lihat ReplyBlocks.
const SkipLate = "lama"

// ReplySkip: pesan terakhir satu kontak yang tidak diproses auto balas.
type ReplySkip struct {
	Reason string `json:"reason"`
	TS     int64  `json:"at"`
}

func (s *Store) SkipReply(ctx context.Context, server, session, contact, reason string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO auto_reply_skips (server, session, contact, reason, ts) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (server, session, contact) DO UPDATE SET reason = excluded.reason, ts = excluded.ts`, server, session, contact, reason, now.Unix())
	return err
}

func (s *Store) LastSkip(ctx context.Context, server, session, contact string) (*ReplySkip, error) {
	var k ReplySkip
	err := s.db.QueryRowContext(ctx, `SELECT reason, ts FROM auto_reply_skips WHERE server = ? AND session = ? AND contact = ?`, server, session, contact).Scan(&k.Reason, &k.TS)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &k, err
}

// ReasonCount: berapa kali (skips: berapa kontak) satu alasan muncul.
type ReasonCount struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

func (s *Store) reasons(ctx context.Context, q string, args ...any) ([]ReasonCount, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReasonCount{}
	for rows.Next() {
		var r ReasonCount
		if err := rows.Scan(&r.Reason, &r.Count); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SkipReasons: kode alasan pesan dilewati sejak waktu itu, per kontak.
func (s *Store) SkipReasons(ctx context.Context, acc Account, since time.Time) ([]ReasonCount, error) {
	return s.reasons(ctx, `SELECT reason, COUNT(*) FROM auto_reply_skips WHERE ts >= ? AND (? = '' OR session = ?) AND (? = '' OR server = ?) GROUP BY reason ORDER BY 2 DESC, 1`,
		since.Unix(), acc.Session, acc.Session, acc.Server, acc.Server)
}

// NoReplyReasons: alasan balasan yang diproses tapi tidak dikirim.
func (s *Store) NoReplyReasons(ctx context.Context, acc Account, since time.Time) ([]ReasonCount, error) {
	return s.reasons(ctx, `SELECT reason, COUNT(*) FROM auto_replies WHERE status IN ('handover','discarded','uncertain') AND updated_at >= ?
		AND (? = '' OR session = ?) AND (? = '' OR server = ?) GROUP BY reason ORDER BY 2 DESC, 1 LIMIT 20`,
		since.Unix(), acc.Session, acc.Session, acc.Server, acc.Server)
}

// Queue: isi satu antrean. Yang selesai dihitung sejak awal rentang.
type Queue struct {
	Pending       int   `json:"pending"`           // menunggu giliran, diproses sendiri
	WaitingReview int   `json:"waiting_review"`    // menunggu persetujuan orang
	Processing    int   `json:"processing"`        // sedang ditulis AI atau dikirim
	Completed     int   `json:"completed"`         // terkirim
	Failed        int   `json:"failed"`            // error, atau hasil kirim tidak pasti
	HandedOver    int   `json:"handed_over"`       // diserahkan ke CS tanpa error
	Discarded     int   `json:"discarded"`         // sengaja tidak dikirim
	OldestPending int64 `json:"oldest_pending_at"` // 0 = tidak ada
}

func (s *Store) ReplyQueue(ctx context.Context, acc Account, since time.Time) (Queue, error) {
	var q Queue
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(status IN ('waiting','ready','approved')), 0), COALESCE(SUM(status = 'review'), 0), COALESCE(SUM(status IN ('writing','sending')), 0),
		COALESCE(SUM(status = 'sent' AND updated_at >= @since), 0),
		COALESCE(SUM((status = 'uncertain' OR (status = 'handover' AND error != '')) AND updated_at >= @since), 0),
		COALESCE(SUM(status = 'handover' AND error = '' AND updated_at >= @since), 0),
		COALESCE(SUM(status = 'discarded' AND updated_at >= @since), 0),
		COALESCE(MIN(CASE WHEN status IN ('waiting','ready','approved') THEN due_at END), 0)
		FROM auto_replies WHERE (@session = '' OR session = @session) AND (@server = '' OR server = @server)`,
		sql.Named("since", since.Unix()), sql.Named("session", acc.Session), sql.Named("server", acc.Server)).
		Scan(&q.Pending, &q.WaitingReview, &q.Processing, &q.Completed, &q.Failed, &q.HandedOver, &q.Discarded, &q.OldestPending)
	return q, err
}

func (s *Store) FollowUpQueue(ctx context.Context, acc Account, since time.Time) (Queue, error) {
	var q Queue
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(f.status = 'approved'), 0), COALESCE(SUM(f.status = 'review'), 0), COALESCE(SUM(f.status = 'sending'), 0),
		COALESCE(SUM(f.status = 'sent' AND f.updated_at >= @since), 0), COALESCE(SUM(f.status = 'uncertain' AND f.updated_at >= @since), 0),
		COALESCE(SUM(f.status = 'discarded' AND f.updated_at >= @since), 0), COALESCE(MIN(CASE WHEN f.status = 'approved' THEN f.updated_at END), 0)
		FROM followups f JOIN leads l ON l.id = f.lead_id WHERE (@session = '' OR l.wa_session = @session) AND (@server = '' OR l.wa_server = @server)`,
		sql.Named("since", since.Unix()), sql.Named("session", acc.Session), sql.Named("server", acc.Server)).
		Scan(&q.Pending, &q.WaitingReview, &q.Processing, &q.Completed, &q.Failed, &q.Discarded, &q.OldestPending)
	return q, err
}

// AutoSendQueue: antrean auto kirim. Leads yang belum dipegang nomor mana pun
// ikut dihitung di tiap nomor.
func (s *Store) AutoSendQueue(ctx context.Context, acc Account, since time.Time) (Queue, error) {
	var q Queue
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM leads WHERE `+queued+` AND (@session = '' OR wa_session IN ('', @session)) AND (@server = '' OR wa_server IN ('', @server))`,
		sql.Named("session", acc.Session), sql.Named("server", acc.Server)).Scan(&q.Pending)
	if err != nil {
		return q, err
	}
	// Auto balas dan auto follow up memakai sumber yang sama; dibedakan dari keterangannya.
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(ok = 1), 0), COALESCE(SUM(ok = 0), 0) FROM events WHERE kind = 'send' AND source = 'auto' AND ts >= @since
		AND detail NOT LIKE 'auto balas%' AND detail NOT LIKE 'follow up%' AND (@session = '' OR session = @session) AND (@server = '' OR server = @server)`,
		sql.Named("since", since.Unix()), sql.Named("session", acc.Session), sql.Named("server", acc.Server)).Scan(&q.Completed, &q.Failed)
	return q, err
}

// LastAutoReply: waktu balasan AI terakhir yang terkirim. auto = hanya yang
// tanpa ditinjau. 0 = belum pernah.
func (s *Store) LastAutoReply(ctx context.Context, acc Account, auto bool) (int64, error) {
	var ts int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(sent_at), 0) FROM auto_replies WHERE status = 'sent' AND (? = '' OR session = ?) AND (? = '' OR server = ?) AND (? = 0 OR manual = 0)`,
		acc.Session, acc.Session, acc.Server, acc.Server, auto).Scan(&ts)
	return ts, err
}

// LastReplyTo: balasan terakhir untuk satu kontak, status apa pun. nil = belum ada.
func (s *Store) LastReplyTo(ctx context.Context, server, session, contact string) (*Reply, error) {
	list, err := s.queryReplies(ctx, `WHERE j.server = ? AND j.session = ? AND j.contact = ? ORDER BY j.id DESC LIMIT 1`, server, session, contact)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// AICall: satu permintaan AI, untuk daftar error.
type AICall struct {
	TS       int64  `json:"at"`
	Purpose  string `json:"purpose"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	LeadID   int64  `json:"lead_id,omitempty"`
	Error    string `json:"error"`
}

func (s *Store) AIErrors(ctx context.Context, purpose string, since time.Time, limit int) ([]AICall, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT ts, purpose, provider, model, COALESCE(lead_id, 0), error FROM ai_usage WHERE error != '' AND ts >= ? AND (? = '' OR purpose = ?) ORDER BY id DESC LIMIT ?`, since.Unix(), purpose, purpose, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AICall{}
	for rows.Next() {
		var c AICall
		if err := rows.Scan(&c.TS, &c.Purpose, &c.Provider, &c.Model, &c.LeadID, &c.Error); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// LastAISuccess: waktu terakhir AI menjawab tanpa error. 0 = belum pernah.
func (s *Store) LastAISuccess(ctx context.Context) (int64, error) {
	var ts int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(ts), 0) FROM ai_usage WHERE error = ''`).Scan(&ts)
	return ts, err
}

// SessionAIUsage: pemakaian AI auto balas per nomor. Fitur lain tidak mencatat
// nomornya.
type SessionAIUsage struct {
	Server    string  `json:"server"`
	Session   string  `json:"session"`
	Replies   int     `json:"replies"`
	TokensIn  int     `json:"tokens_in"`
	TokensOut int     `json:"tokens_out"`
	CostUSD   float64 `json:"cost_usd"`
	Unpriced  int     `json:"unpriced"`
	Errors    int     `json:"errors"`
}

func (s *Store) ReplyUsageBySession(ctx context.Context, acc Account, since time.Time) ([]SessionAIUsage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT server, session, COUNT(*), SUM(tokens_in), SUM(tokens_out), COALESCE(SUM(cost_usd), 0), SUM(cost_usd IS NULL AND tokens_in + tokens_out > 0), SUM(error != '')
		FROM auto_replies WHERE created_at >= ? AND (latency_ms > 0 OR tokens_in + tokens_out > 0) AND (? = '' OR session = ?) AND (? = '' OR server = ?) GROUP BY server, session ORDER BY server, session`,
		since.Unix(), acc.Session, acc.Session, acc.Server, acc.Server)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SessionAIUsage{}
	for rows.Next() {
		var u SessionAIUsage
		if err := rows.Scan(&u.Server, &u.Session, &u.Replies, &u.TokensIn, &u.TokensOut, &u.CostUSD, &u.Unpriced, &u.Errors); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// LeadFollowUps: draft follow up satu leads, terbaru dulu.
func (s *Store) LeadFollowUps(ctx context.Context, leadID int64, limit int) ([]FollowUp, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+followCols+` FROM followups f JOIN leads l ON l.id = f.lead_id WHERE f.lead_id = ? ORDER BY f.id DESC LIMIT ?`, leadID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FollowUp{}
	for rows.Next() {
		f, err := scanFollow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, rows.Err()
}

// OptedOutAt: kapan nomor itu minta berhenti. 0 = tidak pernah.
func (s *Store) OptedOutAt(ctx context.Context, phone string) (int64, error) {
	var ts int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(stopped_at), 0) FROM opt_outs WHERE phone = ?`, phone).Scan(&ts)
	return ts, err
}

// FollowStep: berapa follow up yang sudah terkirim sejak kontak terakhir membalas.
func (s *Store) FollowStep(ctx context.Context, leadID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT `+followStep+` FROM leads WHERE id = ?`, leadID).Scan(&n)
	return n, err
}

// UsageDay: pemakaian AI satu hari (WIB).
type UsageDay struct {
	Day       string  `json:"day"`
	Calls     int     `json:"calls"`
	Errors    int     `json:"errors"`
	TokensIn  int     `json:"tokens_in"`
	TokensOut int     `json:"tokens_out"`
	CostUSD   float64 `json:"cost_usd"`
}

// AIUsageDaily: per hari, terlama dulu. purpose kosong = semua tujuan.
func (s *Store) AIUsageDaily(ctx context.Context, purpose string, since time.Time) ([]UsageDay, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT date(ts + 7 * 3600, 'unixepoch') d, COUNT(*), SUM(error != ''), SUM(tokens_in), SUM(tokens_out), COALESCE(SUM(cost_usd), 0)
		FROM ai_usage WHERE ts >= ? AND (? = '' OR purpose = ?) GROUP BY d ORDER BY d`, since.Unix(), purpose, purpose)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UsageDay{}
	for rows.Next() {
		var u UsageDay
		if err := rows.Scan(&u.Day, &u.Calls, &u.Errors, &u.TokensIn, &u.TokensOut, &u.CostUSD); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
