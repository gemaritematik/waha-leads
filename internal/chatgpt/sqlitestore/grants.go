package sqlitestore

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// Transaksi di file ini selalu dimulai dengan perintah tulis (klaim), baru
// membaca. Dengan begitu kunci tulis SQLite sudah dipegang saat keputusan dibuat.

const grantColumns = `g.id, g.client_id, g.user_id, g.user_version, g.scope, g.resource,
	g.created_at, g.last_used_at, g.revoked_at, g.revoked_reason`

const tokenColumns = `t.grant_id, t.access_hash, t.refresh_hash, t.created_at,
	t.access_expires_at, t.refresh_expires_at, t.rotated_at`

// queryer dipenuhi *sql.DB dan *sql.Tx.
type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// scanGrant membaca grantColumns, diikuti kolom tambahan ke extra.
func scanGrant(row *sql.Row, extra ...any) (core.Grant, error) {
	var (
		g                          core.Grant
		created, lastUsed, revoked int64
	)
	dest := append([]any{&g.ID, &g.ClientID, &g.UserID, &g.UserVersion, &g.Scope, &g.Resource,
		&created, &lastUsed, &revoked, &g.RevokedReason}, extra...)
	if err := row.Scan(dest...); err != nil {
		return core.Grant{}, notFound(err)
	}
	g.CreatedAt, g.LastUsedAt, g.RevokedAt = fromUnix(created), fromUnix(lastUsed), fromUnix(revoked)
	return g, nil
}

func (s *store) CreateGrant(ctx context.Context, g core.Grant, code core.AuthCode) error {
	if code.GrantID != g.ID {
		return errors.New("chatgpt: kode otorisasi menunjuk ke grant lain")
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO chatgpt_oauth_grants
			(id, client_id, user_id, user_version, scope, resource, created_at, last_used_at, revoked_at, revoked_reason)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			g.ID, g.ClientID, g.UserID, g.UserVersion, g.Scope, g.Resource,
			toUnix(g.CreatedAt), toUnix(g.LastUsedAt), toUnix(g.RevokedAt), g.RevokedReason); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO chatgpt_oauth_codes
			(hash, grant_id, redirect_uri, code_challenge, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?)`,
			code.Hash, code.GrantID, code.RedirectURI, code.CodeChallenge,
			toUnix(code.CreatedAt), toUnix(code.ExpiresAt))
		return err
	})
}

func (s *store) ConsumeCode(ctx context.Context, codeHash, clientID string, now time.Time) (core.Grant, core.AuthCode, error) {
	var (
		g    core.Grant
		code core.AuthCode
	)
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		claimed, err := execCount(ctx, tx, `UPDATE chatgpt_oauth_codes SET used_at = ?
			WHERE hash = ? AND used_at = 0 AND grant_id IN
				(SELECT id FROM chatgpt_oauth_grants WHERE client_id = ? AND revoked_at = 0)`,
			toUnix(now), codeHash, clientID)
		if err != nil {
			return err
		}
		var created, expires, used int64
		g, err = scanGrant(tx.QueryRowContext(ctx, `SELECT `+grantColumns+`,
			c.hash, c.grant_id, c.redirect_uri, c.code_challenge, c.created_at, c.expires_at, c.used_at
			FROM chatgpt_oauth_codes c JOIN chatgpt_oauth_grants g ON g.id = c.grant_id
			WHERE c.hash = ? AND g.client_id = ?`, codeHash, clientID),
			&code.Hash, &code.GrantID, &code.RedirectURI, &code.CodeChallenge, &created, &expires, &used)
		if err != nil {
			return err
		}
		code.CreatedAt, code.ExpiresAt = fromUnix(created), fromUnix(expires)
		switch {
		case claimed == 1:
			return nil
		case used != 0:
			if err := revokeGrant(ctx, tx, g.ID, core.RevokedCodeReused, now); err != nil {
				return err
			}
			return core.ErrReused
		case !g.RevokedAt.IsZero():
			return core.ErrRevoked
		}
		return errors.New("chatgpt: kode otorisasi gagal ditandai terpakai")
	})
	if err != nil {
		return core.Grant{}, core.AuthCode{}, err
	}
	return g, code, nil
}

func (s *store) CreateTokens(ctx context.Context, t core.TokenPair) error {
	return s.inTx(ctx, func(tx *sql.Tx) error { return insertTokens(ctx, tx, t) })
}

// insertTokens hanya menyimpan bila grant ada dan belum dicabut.
func insertTokens(ctx context.Context, tx *sql.Tx, t core.TokenPair) error {
	n, err := execCount(ctx, tx, `INSERT INTO chatgpt_oauth_tokens
		(grant_id, access_hash, refresh_hash, created_at, access_expires_at, refresh_expires_at, rotated_at)
		SELECT id, ?, ?, ?, ?, ?, ? FROM chatgpt_oauth_grants WHERE id = ? AND revoked_at = 0`,
		t.AccessHash, t.RefreshHash, toUnix(t.CreatedAt), toUnix(t.AccessExpiresAt),
		toUnix(t.RefreshExpiresAt), toUnix(t.RotatedAt), t.GrantID)
	if err != nil || n == 1 {
		return err
	}
	// Tidak tersimpan: bedakan grant yang dicabut dari yang tidak ada.
	var id string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM chatgpt_oauth_grants WHERE id = ?`, t.GrantID).Scan(&id); err != nil {
		return notFound(err)
	}
	return core.ErrRevoked
}

func (s *store) FindRefresh(ctx context.Context, refreshHash string) (core.Grant, core.TokenPair, error) {
	return findRefresh(ctx, s.db, refreshHash)
}

func findRefresh(ctx context.Context, q queryer, refreshHash string) (core.Grant, core.TokenPair, error) {
	var (
		t                                       core.TokenPair
		created, accessExp, refreshExp, rotated int64
	)
	g, err := scanGrant(q.QueryRowContext(ctx, `SELECT `+grantColumns+`, `+tokenColumns+`
		FROM chatgpt_oauth_tokens t JOIN chatgpt_oauth_grants g ON g.id = t.grant_id
		WHERE t.refresh_hash = ?`, refreshHash),
		&t.GrantID, &t.AccessHash, &t.RefreshHash, &created, &accessExp, &refreshExp, &rotated)
	if err != nil {
		return core.Grant{}, core.TokenPair{}, err
	}
	t.CreatedAt, t.AccessExpiresAt = fromUnix(created), fromUnix(accessExp)
	t.RefreshExpiresAt, t.RotatedAt = fromUnix(refreshExp), fromUnix(rotated)
	return g, t, nil
}

func (s *store) RotateRefresh(ctx context.Context, oldRefreshHash, clientID string, next core.TokenPair, now time.Time) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		claimed, err := execCount(ctx, tx, `UPDATE chatgpt_oauth_tokens SET rotated_at = ?
			WHERE refresh_hash = ? AND rotated_at = 0 AND refresh_expires_at > ? AND grant_id IN
				(SELECT id FROM chatgpt_oauth_grants WHERE client_id = ? AND revoked_at = 0)`,
			toUnix(now), oldRefreshHash, toUnix(now), clientID)
		if err != nil {
			return err
		}
		g, old, err := findRefresh(ctx, tx, oldRefreshHash)
		if err != nil {
			return err
		}
		switch {
		case g.ClientID != clientID:
			return core.ErrNotFound
		case claimed == 1:
			if next.GrantID != g.ID {
				return errors.New("chatgpt: token baru menunjuk ke grant lain")
			}
			return insertTokens(ctx, tx, next)
		case !g.RevokedAt.IsZero():
			return core.ErrRevoked
		case old.JustRotated(now):
			return core.ErrJustRotated
		case !old.RotatedAt.IsZero():
			if err := revokeGrant(ctx, tx, g.ID, core.RevokedRefreshReused, now); err != nil {
				return err
			}
			return core.ErrReused
		}
		return core.ErrExpired
	})
}

func (s *store) FindAccess(ctx context.Context, accessHash string, now time.Time) (core.Grant, error) {
	return scanGrant(s.db.QueryRowContext(ctx, `SELECT `+grantColumns+`
		FROM chatgpt_oauth_tokens t JOIN chatgpt_oauth_grants g ON g.id = t.grant_id
		WHERE t.access_hash = ? AND t.rotated_at = 0 AND t.access_expires_at > ? AND g.revoked_at = 0`,
		accessHash, toUnix(now)))
}

func (s *store) RevokeToken(ctx context.Context, tokenHash, clientID string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE chatgpt_oauth_grants SET revoked_at = ?, revoked_reason = ?
		WHERE client_id = ? AND revoked_at = 0 AND id IN
			(SELECT grant_id FROM chatgpt_oauth_tokens WHERE access_hash = ? OR refresh_hash = ?)`,
		toUnix(now), core.RevokedByClient, clientID, tokenHash, tokenHash)
	return err
}

func (s *store) ListConnections(ctx context.Context, now time.Time) ([]core.Connection, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT g.id, COALESCE(c.name, ''), g.user_id, g.user_version, g.created_at, g.last_used_at
		FROM chatgpt_oauth_grants g LEFT JOIN chatgpt_oauth_clients c ON c.id = g.client_id
		WHERE g.revoked_at = 0 AND EXISTS (SELECT 1 FROM chatgpt_oauth_tokens t
			WHERE t.grant_id = g.id AND t.rotated_at = 0 AND t.refresh_expires_at > ?)
		ORDER BY g.created_at DESC, g.rowid DESC`, toUnix(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []core.Connection
	for rows.Next() {
		var (
			c                 core.Connection
			created, lastUsed int64
		)
		if err := rows.Scan(&c.GrantID, &c.ClientName, &c.UserID, &c.UserVersion, &created, &lastUsed); err != nil {
			return nil, err
		}
		c.CreatedAt, c.LastUsedAt = fromUnix(created), fromUnix(lastUsed)
		list = append(list, c)
	}
	return list, rows.Err()
}

func (s *store) RevokeGrant(ctx context.Context, grantID, reason string, now time.Time) error {
	return revokeGrant(ctx, s.db, grantID, reason, now)
}

// revokeGrant tidak menimpa waktu dan alasan pencabutan yang sudah ada.
func revokeGrant(ctx context.Context, e execer, grantID, reason string, now time.Time) error {
	_, err := e.ExecContext(ctx, `UPDATE chatgpt_oauth_grants SET revoked_at = ?, revoked_reason = ?
		WHERE id = ? AND revoked_at = 0`, toUnix(now), reason, grantID)
	return err
}

func (s *store) TouchGrant(ctx context.Context, grantID string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE chatgpt_oauth_grants SET last_used_at = ?
		WHERE id = ? AND last_used_at <= ?`, toUnix(at), grantID, toUnix(at.Add(-time.Minute)))
	return err
}
