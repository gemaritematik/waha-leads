package tokens

import (
	"context"
	"log/slog"
	"net/url"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// revoke mencabut grant pemilik access atau refresh token (RFC 7009). Token yang
// tidak dikenal atau milik klien lain tetap dijawab sukses, supaya klien tidak
// bisa menebak token yang ada. token_type_hint diabaikan.
func (s *Service) revoke(ctx context.Context, log *slog.Logger, client core.Client, form url.Values) (any, error) {
	token := form.Get("token")
	if token == "" {
		return nil, core.ErrInvalidRequest("token wajib diisi.")
	}
	if len(token) <= core.MaxSecretLen { // lebih panjang = pasti tidak dikenal
		if err := s.d.Grants.RevokeToken(ctx, s.d.Secrets.Hash(token), client.ID, s.d.Now()); err != nil {
			return nil, err
		}
	}
	log.InfoContext(ctx, "chatgpt: permintaan pencabutan token diproses")
	return struct{}{}, nil
}
