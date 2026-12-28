package sqlitestore

import (
	"context"
	"database/sql"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// codeRetention: lama kode disimpan setelah kedaluwarsa, supaya pemakaian ulang
// masih terdeteksi.
const codeRetention = 24 * time.Hour

// Cleanup menghapus dari anak ke induk; tidak bergantung pada foreign_keys.
func (s *store) Cleanup(ctx context.Context, now, unusedBefore time.Time) (core.CleanupResult, error) {
	var r core.CleanupResult
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		for _, step := range []struct {
			count *int64
			query string
			args  []any
		}{
			{&r.Codes, `DELETE FROM chatgpt_oauth_codes WHERE expires_at < ?`,
				[]any{toUnix(now.Add(-codeRetention))}},
			{&r.Tokens, `DELETE FROM chatgpt_oauth_tokens WHERE refresh_expires_at <= ?`,
				[]any{toUnix(now)}},
			{&r.Grants, `DELETE FROM chatgpt_oauth_grants
				WHERE NOT EXISTS (SELECT 1 FROM chatgpt_oauth_codes c WHERE c.grant_id = chatgpt_oauth_grants.id)
				AND NOT EXISTS (SELECT 1 FROM chatgpt_oauth_tokens t WHERE t.grant_id = chatgpt_oauth_grants.id)`, nil},
			{&r.Clients, `DELETE FROM chatgpt_oauth_clients WHERE last_used_at = 0 AND created_at < ?
				AND NOT EXISTS (SELECT 1 FROM chatgpt_oauth_grants g WHERE g.client_id = chatgpt_oauth_clients.id)`,
				[]any{toUnix(unusedBefore)}},
		} {
			n, err := execCount(ctx, tx, step.query, step.args...)
			if err != nil {
				return err
			}
			*step.count = n
		}
		return nil
	})
	if err != nil {
		return core.CleanupResult{}, err
	}
	return r, nil
}
