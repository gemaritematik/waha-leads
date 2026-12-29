package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// Metode autentikasi klien di endpoint token dan revoke.
const (
	AuthMethodNone  = "none"
	AuthMethodPost  = "client_secret_post"
	AuthMethodBasic = "client_secret_basic"
)

// AuthMethods sesuai urutan yang diiklankan di metadata.
func AuthMethods() []string { return []string{AuthMethodNone, AuthMethodPost, AuthMethodBasic} }

// Grant type yang didukung.
const (
	GrantAuthorizationCode = "authorization_code"
	GrantRefreshToken      = "refresh_token"
)

// GrantTypes sesuai urutan yang diiklankan di metadata.
func GrantTypes() []string { return []string{GrantAuthorizationCode, GrantRefreshToken} }

// Prefix nilai yang dibuat Secrets.Generate.
const (
	PrefixClient       = "wl_client_"
	PrefixClientSecret = "wl_cs_"
	PrefixGrant        = "wl_grant_"
	PrefixCode         = "wl_code_"
	PrefixAccess       = "wl_at_"
	PrefixRefresh      = "wl_rt_"
)

// Batas panjang input dari luar (byte).
const (
	MaxClientIDLen    = 80
	MaxRedirectURILen = 512
	MaxStateLen       = 2048
	MaxSecretLen      = 200
)

// Alasan pencabutan grant, disimpan di database dan boleh masuk log.
const (
	RevokedCodeReused    = "code_reused"
	RevokedRefreshReused = "refresh_reused"
	RevokedByClient      = "client_revoked"
	RevokedUserInvalid   = "user_invalid"
	RevokedByOwner       = "owner_revoked" // tombol Putuskan di dashboard
)

// Client adalah aplikasi yang terdaftar (RFC 7591). Waktu nol = belum pernah.
type Client struct {
	ID           string
	SecretHash   string // "" untuk klien publik
	Name         string // sudah dibersihkan; boleh ""
	RedirectURIs []string
	AuthMethod   string
	RegisteredIP string
	CreatedAt    time.Time
	LastUsedAt   time.Time
}

// Grant adalah satu persetujuan pengguna untuk satu klien. Semua kode dan token
// yang lahir dari persetujuan itu ("family") menunjuk ke satu grant, jadi
// mencabut grant mematikan semuanya sekaligus.
type Grant struct {
	ID            string
	ClientID      string
	UserID        string
	UserVersion   string // User.Version saat menyetujui
	Scope         string
	Resource      string // selalu terisi
	CreatedAt     time.Time
	LastUsedAt    time.Time
	RevokedAt     time.Time
	RevokedReason string
}

// Connection adalah sambungan aktif untuk ditampilkan di dashboard.
type Connection struct {
	GrantID     string
	ClientName  string // klaim pendaftar, "" = tanpa nama
	UserID      string
	UserVersion string
	CreatedAt   time.Time
	LastUsedAt  time.Time
}

// AuthCode adalah kode otorisasi; hanya hash-nya yang disimpan.
type AuthCode struct {
	Hash          string
	GrantID       string
	RedirectURI   string
	CodeChallenge string
	CreatedAt     time.Time
	ExpiresAt     time.Time
}

// TokenPair adalah satu access token dan refresh token pasangannya. Saat
// refresh token diputar, baris lama (termasuk access token-nya) mati.
type TokenPair struct {
	GrantID          string
	AccessHash       string
	RefreshHash      string
	CreatedAt        time.Time
	AccessExpiresAt  time.Time
	RefreshExpiresAt time.Time
	RotatedAt        time.Time // nol = belum diputar
}

// User adalah akun host yang boleh menyetujui sambungan.
type User struct {
	ID   string // stabil, mis. "admin"
	Name string // ditampilkan / dicatat
	// Version berubah setiap kali username atau password berubah, dan bukan
	// rahasia (mis. SHA-256 dari username + hash bcrypt). Kode dan token yang
	// dibuat dengan versi lain langsung tidak berlaku.
	Version string
}

// Principal adalah hasil verifikasi access token.
type Principal struct {
	GrantID  string
	ClientID string
	UserID   string
	Scope    string
}

type principalKey struct{}

// WithPrincipal menaruh Principal di context untuk handler MCP.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom mengambil Principal yang dipasang guard.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// AuthorizationRequest adalah permintaan otorisasi yang SUDAH divalidasi.
type AuthorizationRequest struct {
	Client         Client
	RedirectURI    string // persis salah satu Client.RedirectURIs
	RedirectOrigin string // scheme://host[:port] dari RedirectURI, untuk CSP
	RedirectHost   string // host[:port], untuk ditampilkan
	State          string // "" = tidak dikirim
	CodeChallenge  string
	Scope          string
	Resource       string
}

// Param adalah satu input tersembunyi di form.
type Param struct{ Name, Value string }

// FormParams mengembalikan parameter OAuth untuk dibawa di form tersembunyi.
// Semuanya divalidasi ulang saat form dikirim.
func (a AuthorizationRequest) FormParams() []Param {
	out := []Param{
		{ParamResponseType, "code"},
		{ParamClientID, a.Client.ID},
		{ParamRedirectURI, a.RedirectURI},
		{ParamCodeChallenge, a.CodeChallenge},
		{ParamCodeChallengeMethod, "S256"},
		{ParamScope, a.Scope},
		{ParamResource, a.Resource},
	}
	if a.State != "" {
		out = append(out, Param{ParamState, a.State})
	}
	return out
}

// Binding adalah sidik jari FormParams. Token CSRF diikat ke nilai ini supaya
// token dari satu permintaan tidak berlaku untuk permintaan lain.
func (a AuthorizationRequest) Binding() string {
	var b strings.Builder
	for _, p := range a.FormParams() {
		// Panjang ditulis dulu supaya batas antar nilai tidak bisa digeser.
		b.WriteString(p.Name + ":" + strconv.Itoa(len(p.Value)) + ":" + p.Value + ";")
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// Nama parameter OAuth.
const (
	ParamResponseType        = "response_type"
	ParamClientID            = "client_id"
	ParamRedirectURI         = "redirect_uri"
	ParamCodeChallenge       = "code_challenge"
	ParamCodeChallengeMethod = "code_challenge_method"
	ParamState               = "state"
	ParamScope               = "scope"
	ParamResource            = "resource"
)

// Nama field form halaman login/persetujuan, disepakati paket authorize dan pages.
const (
	FieldCSRF     = "csrf_token"
	FieldUsername = "username"
	FieldPassword = "password"
	FieldDecision = "decision"

	DecisionApprove = "approve"
	DecisionDeny    = "deny"
)

// RefreshReuseGrace: refresh token lama yang datang lagi secepat ini setelah
// diputar dianggap refresh ganda dari klien yang sama, bukan token bocor.
// Tetap ditolak, tetapi grant tidak dicabut.
const RefreshReuseGrace = 10 * time.Second

// JustRotated melaporkan apakah refresh token diputar kurang dari
// RefreshReuseGrace yang lalu.
func (t TokenPair) JustRotated(now time.Time) bool {
	return !t.RotatedAt.IsZero() && now.Before(t.RotatedAt.Add(RefreshReuseGrace))
}
