package store

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
)

// stopRe: balasan yang diawali "STOP" (boleh didahului emoji/tanda baca).
var stopRe = regexp.MustCompile(`(?i)^[^\pL\pN]*stop\b`)

// IsStop: kontak minta berhenti dihubungi.
func IsStop(body string) bool { return stopRe.MatchString(body) }

// Kontak yang pernah membalas STOP, per nomor telepon. Terpisah dari messages
// dan leads supaya tetap diingat setelah chat atau leads-nya dihapus.
const optOutSchema = `
CREATE TABLE opt_outs (
	phone      TEXT PRIMARY KEY,
	stopped_at INTEGER NOT NULL
);`

// notOptedOut: syarat SQL untuk tabel leads.
const notOptedOut = `phone NOT IN (SELECT phone FROM opt_outs)`

// optOutReason tampil sebagai alasan leads dilewati auto kirim.
const optOutReason = "Kontak ini pernah membalas STOP, jadi tidak dikirimi auto kirim."

// recordOptOut mencatat nomor yang membalas STOP. Waktu STOP pertama dipertahankan.
func recordOptOut(ctx context.Context, tx *sql.Tx, phone string, ts int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO opt_outs (phone, stopped_at) VALUES (?, ?) ON CONFLICT(phone) DO NOTHING`, phone, ts)
	return err
}

func optedOut(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, phone string) (bool, error) {
	var yes bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM opt_outs WHERE phone = ?)`, phone).Scan(&yes)
	return yes, err
}

// migrateOptOuts membuat tabelnya dan mengisinya dari STOP yang sudah tercatat.
// Hanya sekali: tabel dan isinya dibuat dalam satu transaksi.
func migrateOptOuts(db *sql.DB) error {
	ctx := context.Background()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var have int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'opt_outs'`).Scan(&have); err != nil || have > 0 {
		return err
	}
	if _, err := tx.Exec(optOutSchema); err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT COALESCE(l.phone, ''), m.chat_id, m.body, m.ts FROM messages m
		LEFT JOIN leads l ON l.id = m.lead_id
		WHERE m.from_me = 0 AND m.body LIKE '%stop%' ORDER BY m.ts`)
	if err != nil {
		return err
	}
	type stop struct {
		phone string
		ts    int64
	}
	var stops []stop
	for rows.Next() {
		var phone, chat, body string
		var ts int64
		if err := rows.Scan(&phone, &chat, &body, &ts); err != nil {
			rows.Close()
			return err
		}
		if phone == "" { // belum tersambung ke leads: nomornya dari chatId, kecuali @lid
			if n, server, ok := strings.Cut(chat, "@"); ok && (server == "c.us" || server == "s.whatsapp.net") {
				phone = n
			}
		}
		if phone != "" && IsStop(body) {
			stops = append(stops, stop{phone, ts})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, st := range stops {
		if err := recordOptOut(ctx, tx, st.phone, st.ts); err != nil {
			return err
		}
	}
	return tx.Commit()
}
