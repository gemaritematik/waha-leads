package store

import (
	"context"
	"database/sql"
	"time"
)

// Chat yang dihapus dari dashboard. WAHA (NOWEB) tidak bisa menghapus chat, jadi
// yang disimpan adalah waktunya: pesan sampai waktu itu tidak ditampilkan dan
// tidak dicatat lagi. chat berisi chatId dan, kalau diketahui, nomor kontaknya,
// karena chat yang sama bisa muncul sebagai @lid atau @c.us.
const deletedChatSchema = `
CREATE TABLE IF NOT EXISTS deleted_chats (
	server     TEXT NOT NULL,
	session    TEXT NOT NULL,
	chat       TEXT NOT NULL,
	deleted_at INTEGER NOT NULL,
	PRIMARY KEY (server, session, chat)
);`

// DeleteChat menghapus pesan tercatat satu chat di satu nomor WA dan menandai
// chatnya terhapus. phone boleh kosong. Leads-nya tetap ada.
func (s *Store) DeleteChat(ctx context.Context, server, session, chatID, phone string, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, key := range []string{chatID, phone} {
		if key == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO deleted_chats (server, session, chat, deleted_at) VALUES (?, ?, ?, ?)
			ON CONFLICT (server, session, chat) DO UPDATE SET deleted_at = excluded.deleted_at`, server, session, key, at.Unix()); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE server = ? AND session = ? AND ts <= ?
		AND (chat_id = ? OR (? != '' AND (chat_id IN (? || '@c.us', ? || '@s.whatsapp.net') OR lead_id = (SELECT id FROM leads WHERE phone = ?))))`,
		server, session, at.Unix(), chatID, phone, phone, phone, phone); err != nil {
		return err
	}
	return tx.Commit()
}

// ChatDeletedAt: waktu Unix terakhir chat itu dihapus, 0 = tidak pernah.
func (s *Store) ChatDeletedAt(ctx context.Context, server, session, chatID, phone string) (int64, error) {
	var at sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(deleted_at) FROM deleted_chats
		WHERE server = ? AND session = ? AND chat IN (?, ?) AND chat != ''`, server, session, chatID, phone).Scan(&at)
	return at.Int64, err
}

// DeleteLeads menghapus leads beserta pesan tercatatnya. Statistik kirim tetap
// ada tanpa nama leads. ID yang tidak ada dilewati; hasilnya jumlah yang dihapus.
func (s *Store) DeleteLeads(ctx context.Context, ids []int64) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n := 0
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE lead_id = ?`, id); err != nil {
			return 0, err
		}
		r, err := tx.ExecContext(ctx, `DELETE FROM leads WHERE id = ?`, id)
		if err != nil {
			return 0, err
		}
		c, err := r.RowsAffected()
		if err != nil {
			return 0, err
		}
		n += int(c)
	}
	return n, tx.Commit()
}
