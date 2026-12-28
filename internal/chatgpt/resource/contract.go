// Package resource melayani metadata OAuth dan menjaga endpoint MCP dengan
// access token.
package resource

import (
	"log/slog"
	"net/http"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// GuardDeps adalah kebutuhan NewGuard. File ini milik fondasi; jangan diubah.
type GuardDeps struct {
	Config   core.Config
	Verifier core.AccessVerifier
	Limiter  core.RateLimiter
	Log      *slog.Logger
	Next     http.Handler // server MCP milik host
}
