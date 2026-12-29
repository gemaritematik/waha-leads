package chatgpt

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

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

const cleanupInterval = time.Hour

// Module adalah connector yang siap dipasang.
type Module struct {
	status   Status
	handlers map[string]http.Handler // dipakai hanya bila StatusReady
	store    core.Store
	config   core.Config
	log      *slog.Logger
	now      core.Clock
	interval time.Duration
	users    core.UserAuthenticator
}

// openStore membuka penyimpanan; diganti di tes.
type openStore func(context.Context, *sql.DB) (core.Store, error)

// Setup menyiapkan connector. Tidak pernah gagal dan tidak panik: masalah
// dicatat ke log dan menghasilkan StatusUnavailable, supaya layanan host lain
// tetap jalan.
func Setup(ctx context.Context, o Options) *Module { return setup(ctx, o, sqlitestore.New) }

func setup(ctx context.Context, o Options, open openStore) *Module {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	m := &Module{status: StatusDisabled, log: o.Log, now: o.Now, interval: cleanupInterval}

	cfg, enabled, err := LoadConfig(o)
	if !enabled {
		if err != nil {
			o.Log.Error("connector ChatGPT dimatikan karena pengaturan salah", "error", err)
		}
		return m
	}
	if err == nil {
		err = m.assemble(ctx, cfg, o, open)
	}
	if err != nil {
		m.status = StatusUnavailable
		o.Log.Error("connector ChatGPT tidak tersedia", "error", err)
		return m
	}
	m.status = StatusReady
	o.Log.Info("connector ChatGPT siap", "url", cfg.ResourceURL())
	return m
}

// assemble merangkai semua paket. Panik diubah menjadi error supaya kesalahan di
// connector tidak menjatuhkan layanan host.
func (m *Module) assemble(ctx context.Context, cfg core.Config, o Options, open openStore) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panik saat menyiapkan: %v", p)
		}
	}()
	if err := checkOptions(o); err != nil {
		return err
	}
	store, err := open(ctx, o.DB)
	if err != nil {
		return fmt.Errorf("menyiapkan tabel: %w", err)
	}
	// Kunci hanya di memori: restart membuat form yang sedang terbuka kedaluwarsa.
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return fmt.Errorf("membuat kunci CSRF: %w", err)
	}

	secrets, rules := policy.NewSecrets(), policy.New(cfg)
	limiter := ratelimit.New(core.DefaultLimits(), o.Now)
	ip := clientip.New(cfg.TrustedProxies)
	cl := clients.New(clients.Deps{
		Config: cfg, Store: store, Secrets: secrets, Policy: rules, Limiter: limiter, ClientIP: ip, Log: o.Log, Now: o.Now,
	})
	tk := tokens.New(tokens.Deps{
		Config: cfg, Clients: store, Grants: store, ClientAuth: cl, Secrets: secrets, Policy: rules,
		Users: o.Users, Limiter: limiter, ClientIP: ip, Log: o.Log, Now: o.Now,
	})
	resourceMeta, serverMeta := resource.NewResourceMetadata(cfg), resource.NewServerMetadata(cfg)

	m.config, m.store, m.users = cfg, store, o.Users
	m.handlers = map[string]http.Handler{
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
	}
	return nil
}

// checkOptions memastikan host mengisi semua yang wajib. Title dan Permissions
// ikut wajib karena halaman persetujuan harus menyebutkan apa yang diizinkan.
func checkOptions(o Options) error {
	var missing []string
	for _, f := range []struct {
		name  string
		empty bool
	}{
		{"Title", strings.TrimSpace(o.Title) == ""},
		{"Permissions", len(o.Permissions) == 0},
		{"DB", o.DB == nil},
		{"Users", o.Users == nil},
		{"MCP", o.MCP == nil},
	} {
		if f.empty {
			missing = append(missing, f.name)
		}
	}
	if len(missing) > 0 {
		return errors.New("Options belum diisi: " + strings.Join(missing, ", "))
	}
	return nil
}

// Status melaporkan keadaan modul.
func (m *Module) Status() Status { return m.status }

// Mount memasang semua route ke mux. StatusDisabled tidak memasang apa pun.
func (m *Module) Mount(mux Mux) {
	if m.status == StatusDisabled {
		return
	}
	for _, path := range core.Paths() {
		h := m.handlers[path]
		if m.status != StatusReady {
			h = http.HandlerFunc(unavailable)
		}
		mux.Handle(path, h)
	}
}

func unavailable(w http.ResponseWriter, _ *http.Request) {
	core.WriteOAuthError(w, core.ErrUnavailable())
}

// Run membersihkan data kedaluwarsa secara berkala sampai ctx selesai. Langsung
// kembali bila status bukan StatusReady.
func (m *Module) Run(ctx context.Context) {
	if m.status != StatusReady {
		return
	}
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		m.cleanup(ctx)
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}

func (m *Module) cleanup(ctx context.Context) {
	now := m.now()
	res, err := m.store.Cleanup(ctx, now, now.Add(-m.config.UnusedClientTTL))
	switch {
	case ctx.Err() != nil: // sedang berhenti
	case err != nil:
		m.log.Error("connector ChatGPT gagal membersihkan data", "error", err)
	case res != core.CleanupResult{}:
		m.log.Info("connector ChatGPT membersihkan data",
			"codes", res.Codes, "tokens", res.Tokens, "grants", res.Grants, "clients", res.Clients)
	}
}
