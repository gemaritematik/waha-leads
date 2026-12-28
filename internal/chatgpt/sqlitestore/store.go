// Package sqlitestore menyimpan data OAuth connector di SQLite.
//
// Host memakai SetMaxOpenConns(1), jadi di dalam transaksi hanya tx yang boleh
// dipakai; memakai db saat transaksi terbuka akan deadlock.
package sqlitestore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

type store struct{ db *sql.DB }

var _ core.Store = (*store)(nil)

// New membuat tabel chatgpt_oauth_* bila belum ada dan mengembalikan Store.
// db tetap milik host: jangan ditutup dan jangan diubah pengaturannya.
func New(ctx context.Context, db *sql.DB) (core.Store, error) {
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return nil, fmt.Errorf("membuat tabel connector ChatGPT: %w", err)
	}
	return &store{db: db}, nil
}

// inTx menjalankan fn dalam satu transaksi. ErrReused tetap di-commit karena
// pencabutan grant harus tersimpan; error lain membatalkan semuanya.
func (s *store) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // tidak berpengaruh setelah Commit
	result := fn(tx)
	if result != nil && !errors.Is(result, core.ErrReused) {
		return result
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return result
}

// execer dipenuhi *sql.DB dan *sql.Tx.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// execCount menjalankan perintah dan mengembalikan jumlah baris yang berubah.
func execCount(ctx context.Context, e execer, query string, args ...any) (int64, error) {
	res, err := e.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// toUnix dan fromUnix: waktu nol disimpan sebagai 0.
func toUnix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func fromUnix(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(n, 0).UTC()
}

// notFound menerjemahkan sql.ErrNoRows menjadi core.ErrNotFound.
func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return core.ErrNotFound
	}
	return err
}
