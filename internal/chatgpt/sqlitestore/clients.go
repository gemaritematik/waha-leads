package sqlitestore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/netip"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// unusedClient: klien yang belum pernah menukar kode dan tidak punya grant.
const unusedClient = `last_used_at = 0 AND NOT EXISTS
	(SELECT 1 FROM chatgpt_oauth_grants g WHERE g.client_id = chatgpt_oauth_clients.id)`

// CreateClient menggusur paling banyak satu klien tak terpakai bila penuh, supaya
// pendaftaran anonim tidak bisa memblokir pemilik.
func (s *store) CreateClient(ctx context.Context, c core.Client, maxClients int) error {
	uris, err := json.Marshal(c.RedirectURIs)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		// Penyimpanan diulang setelah menggusur; syarat jumlahnya ada di INSERT,
		// jadi pendaftaran bersamaan tidak bisa melewati batas.
		n, err := insertClient(ctx, tx, c, string(uris), maxClients)
		if err != nil || n == 1 {
			return err
		}
		if err := evictClient(ctx, tx); err != nil {
			return err
		}
		if n, err = insertClient(ctx, tx, c, string(uris), maxClients); err != nil {
			return err
		}
		if n == 0 {
			return core.ErrClientLimit
		}
		return nil
	})
}

func insertClient(ctx context.Context, tx *sql.Tx, c core.Client, uris string, maxClients int) (int64, error) {
	return execCount(ctx, tx, `INSERT INTO chatgpt_oauth_clients
			(id, secret_hash, name, redirect_uris, auth_method, registered_ip, created_at, last_used_at)
			SELECT ?, ?, ?, ?, ?, ?, ?, ?
			WHERE (SELECT COUNT(*) FROM chatgpt_oauth_clients) < ?`,
		c.ID, c.SecretHash, c.Name, uris, c.AuthMethod, c.RegisteredIP,
		toUnix(c.CreatedAt), toUnix(c.LastUsedAt), maxClients)
}

// evictClient menghapus klien tak terpakai tertua dari jaringan yang paling
// banyak mendaftar. Saat dibanjiri, yang tergusur adalah klien si pembanjir,
// bukan klien pemilik yang sedang disambungkan.
func evictClient(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, registered_ip FROM chatgpt_oauth_clients
		WHERE `+unusedClient+` ORDER BY created_at, rowid`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type group struct {
		oldest string
		n      int
	}
	groups := map[string]*group{}
	var worst *group
	for rows.Next() {
		var id, ip string
		if err := rows.Scan(&id, &ip); err != nil {
			return err
		}
		g := groups[network(ip)]
		if g == nil {
			g = &group{oldest: id}
			groups[network(ip)] = g
		}
		if g.n++; worst == nil || g.n > worst.n {
			worst = g
		}
	}
	if err := rows.Err(); err != nil || worst == nil {
		return err
	}
	rows.Close() // satu koneksi: tutup sebelum perintah berikutnya
	_, err = tx.ExecContext(ctx, `DELETE FROM chatgpt_oauth_clients WHERE id = ?`, worst.oldest)
	return err
}

// network menggabungkan IPv6 per /64, karena satu pelanggan menguasai seluruhnya.
func network(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil || addr.Unmap().Is4() {
		return ip
	}
	return netip.PrefixFrom(addr.WithZone(""), 64).Masked().String()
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
