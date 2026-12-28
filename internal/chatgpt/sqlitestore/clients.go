package sqlitestore

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// CreateClient menghitung dan menyimpan dalam satu perintah, jadi pendaftaran
// bersamaan tidak bisa melewati batas.
func (s *store) CreateClient(ctx context.Context, c core.Client, maxClients int) error {
	uris, err := json.Marshal(c.RedirectURIs)
	if err != nil {
		return err
	}
	n, err := execCount(ctx, s.db, `INSERT INTO chatgpt_oauth_clients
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
