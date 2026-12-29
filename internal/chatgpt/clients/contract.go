// Package clients menangani registrasi klien dinamis (RFC 7591) dan autentikasi
// klien di endpoint token dan revoke.
package clients

import (
	"log/slog"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// Deps adalah kebutuhan paket ini. File ini milik fondasi; jangan diubah.
type Deps struct {
	Config   core.Config
	Store    core.ClientStore
	Secrets  core.Secrets
	Policy   core.Policy
	Limiter  core.RateLimiter
	ClientIP core.ClientIPResolver
	Log      *slog.Logger
	Now      core.Clock
}

var _ core.ClientAuthenticator = (*Service)(nil)
