package chatgpt

import (
	"context"
	"net/http"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/authorize"
	"github.com/sodikinnaa/waha-leads/internal/chatgpt/clientip"
	"github.com/sodikinnaa/waha-leads/internal/chatgpt/clients"
	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
	"github.com/sodikinnaa/waha-leads/internal/chatgpt/pages"
	"github.com/sodikinnaa/waha-leads/internal/chatgpt/policy"
	"github.com/sodikinnaa/waha-leads/internal/chatgpt/ratelimit"
	"github.com/sodikinnaa/waha-leads/internal/chatgpt/resource"
	"github.com/sodikinnaa/waha-leads/internal/chatgpt/sqlitestore"
	"github.com/sodikinnaa/waha-leads/internal/chatgpt/tokens"
)

// Pemeriksaan saat kompilasi: semua paket bisa dirangkai dengan tanda tangan
// yang disepakati. Tidak dijalankan; perakitan sebenarnya ada di module.go.
var _ = func(ctx context.Context, cfg core.Config, o Options, key []byte) (map[string]http.Handler, error) {
	store, err := sqlitestore.New(ctx, o.DB)
	if err != nil {
		return nil, err
	}
	var (
		secrets = policy.NewSecrets()
		rules   = policy.New(cfg)
		limiter = ratelimit.New(core.DefaultLimits(), o.Now)
		ip      = clientip.New(cfg.TrustedProxies)
	)
	cl := clients.New(clients.Deps{
		Config: cfg, Store: store, Secrets: secrets, Policy: rules, Limiter: limiter, ClientIP: ip, Log: o.Log, Now: o.Now,
	})
	tk := tokens.New(tokens.Deps{
		Config: cfg, Clients: store, Grants: store, ClientAuth: cl, Secrets: secrets, Policy: rules,
		Users: o.Users, Limiter: limiter, ClientIP: ip, Log: o.Log, Now: o.Now,
	})
	resourceMeta, serverMeta := resource.NewResourceMetadata(cfg), resource.NewServerMetadata(cfg)
	return map[string]http.Handler{
		core.PathMCP:      resource.NewGuard(resource.GuardDeps{Config: cfg, Verifier: tk, Limiter: limiter, Log: o.Log, Next: o.MCP}),
		core.PathRegister: cl.RegisterHandler(),
		core.PathAuthorize: authorize.New(authorize.Deps{
			Config: cfg, Clients: store, Grants: store, Secrets: secrets, Policy: rules, Users: o.Users,
			Pages: pages.NewRenderer(cfg), CSRF: pages.NewCSRF(pages.CSRFDeps{Config: cfg, Key: key, Now: o.Now}),
			Limiter: limiter, ClientIP: ip, Log: o.Log, Now: o.Now,
		}),
		core.PathToken:               tk.TokenHandler(),
		core.PathRevoke:              tk.RevokeHandler(),
		core.PathResourceMetadata:    resourceMeta,
		core.PathResourceMetadataMCP: resourceMeta,
		core.PathServerMetadata:      serverMeta,
		core.PathServerMetadataMCP:   serverMeta,
	}, nil
}

var (
	_ Mux                                      = (*http.ServeMux)(nil)
	_ func(Options) (core.Config, bool, error) = LoadConfig
	_ func(context.Context, Options) *Module   = Setup
	_ interface {
		Status() Status
		Mount(Mux)
		Run(context.Context)
	} = (*Module)(nil)
)
