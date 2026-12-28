package sqlitestore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// unusedClient: klien yang belum pernah menukar kode dan tidak punya grant.
const unusedClient = `last_used_at = 0 AND NOT EXISTS
	(SELECT 1 FROM chatgpt_oauth_grants g WHERE g.client_id = chatgpt_oauth_clients.id)`

// CreateClient menggusur paling banyak satu klien tak terpakai bila penuh, supaya
// pendaftaran anonim tidak bisa memblokir pemilik. Menghitung dan menyimpan ada
// di satu perintah, jadi pendaftaran bersamaan tidak bisa melewati batas.
func (s *store) CreateClient(ctx context.Context, c core.Client, maxClients int, evictBefore time.Time) error {
	uris, err := json.Marshal(c.RedirectURIs)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM chatgpt_oauth_clients WHERE id = (
			SELECT id FROM chatgpt_oauth_clients
			WHERE (SELECT COUNT(*) FROM chatgpt_oauth_clients) >= ? AND created_at < ? AND `+unusedClient+`
			ORDER BY created_at LIMIT 1)`, maxClients, toUnix(evictBefore)); err != nil {
			return err
		}
		n, err := execCount(ctx, tx, `INSERT INTO chatgpt_oauth_clients
			(id, secret_hash, name, redirect_uris, auth_method, registered_ip, created_at, last_used_at)
			SELECT ?, ?, ?, ?, ?, ?, ?, ?
			WHERE (SELECT COUNT(*) FROM chatgpt_oauth_clients) < ?`,
			c.ID, c.SecretHash, c.Name, string(uris), c.AuthMethod, c.RegisteredIP,
			toUnix(c.CreatedAt), toUnix(c.LastUsedAt), maxClients)
		if err != nil {
			return err
		}
		if n == 0 {
			return core.ErrClientLimit
		}
		return nil
	})
}

func (s *store) GetClient(ctx context.Context, id string) (core.Client, error) {
	var (
		c                 core.Client
		uris              string
		created, lastUsed int64
	)
	err := s.db.QueryRowContext(ctx, `SELECT id, secret_hash, name, redirect_uris, auth_method,
		registered_ip, created_at, last_used_at FROM chatgpt_oauth_clients WHERE id = ?`, id).
		Scan(&c.ID, &c.SecretHash, &c.Name, &uris, &c.AuthMethod, &c.RegisteredIP, &created, &lastUsed)
	if err != nil {
		return core.Client{}, notFound(err)
	}
	if err := json.Unmarshal([]byte(uris), &c.RedirectURIs); err != nil {
		return core.Client{}, fmt.Errorf("membaca redirect_uris klien: %w", err)
	}
	c.CreatedAt, c.LastUsedAt = fromUnix(created), fromUnix(lastUsed)
	return c, nil
}

func (s *store) TouchClient(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE chatgpt_oauth_clients SET last_used_at = ? WHERE id = ?`, toUnix(at), id)
	return err
}
