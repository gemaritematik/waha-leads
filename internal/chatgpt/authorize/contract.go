// Package authorize menangani endpoint otorisasi: validasi permintaan, login,
// persetujuan, dan penerbitan kode.
package authorize

import (
	"log/slog"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// Deps adalah kebutuhan paket ini. File ini milik fondasi; jangan diubah.
type Deps struct {
	Config   core.Config
	Clients  core.ClientStore
	Grants   core.GrantStore
	Secrets  core.Secrets
	Policy   core.Policy
	Users    core.UserAuthenticator
	Pages    core.PageRenderer
	CSRF     core.CSRF
	Limiter  core.RateLimiter
	ClientIP core.ClientIPResolver
	Log      *slog.Logger
	Now      core.Clock
}
