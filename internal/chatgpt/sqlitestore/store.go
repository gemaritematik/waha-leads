// Package sqlitestore menyimpan data OAuth connector di SQLite.
package sqlitestore

import (
	"context"
	"database/sql"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// New membuat tabel chatgpt_oauth_* bila belum ada dan mengembalikan Store.
// db tetap milik host: jangan ditutup dan jangan diubah pengaturannya.
//
// KERANGKA: isi diganti paket kerja 1; tanda tangan tetap.
func New(ctx context.Context, db *sql.DB) (core.Store, error) {
	return nil, core.ErrNotImplemented
}
