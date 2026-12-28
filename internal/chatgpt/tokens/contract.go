// Package tokens menukar kode, memutar refresh token, mencabut token, dan
// memeriksa access token.
package tokens

import (
	"log/slog"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// Deps adalah kebutuhan paket ini. File ini milik fondasi; jangan diubah.
type Deps struct {
	Config     core.Config
	Clients    core.ClientStore // hanya TouchClient
	Grants     core.GrantStore
	ClientAuth core.ClientAuthenticator
	Secrets    core.Secrets
	Policy     core.Policy
	Users      core.UserAuthenticator // hanya CheckUser
	Limiter    core.RateLimiter
	ClientIP   core.ClientIPResolver
	Log        *slog.Logger
	Now        core.Clock
}

var _ core.AccessVerifier = (*Service)(nil)
