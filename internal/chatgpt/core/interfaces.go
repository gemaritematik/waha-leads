package core

import (
	"context"
	"net/http"
	"time"
)

// ---- Disediakan host ----

// UserAuthenticator menghubungkan connector ke login milik host.
type UserAuthenticator interface {
	// Authenticate memeriksa username dan password. Salah = ErrInvalidCredentials
	// (tanpa membedakan username atau password yang salah).
	Authenticate(ctx context.Context, username, password string) (User, error)
	// CheckUser memastikan akun userID masih ada dan versinya masih sama.
	// Tidak berlaku lagi = ErrUserInvalid. Dipanggil di setiap request MCP,
	// jadi harus murah (tanpa bcrypt).
	CheckUser(ctx context.Context, userID, version string) error
}

// ---- Penyimpanan (paket sqlitestore) ----

// Store menyimpan klien, grant, kode, dan token. Semua rahasia sudah berupa hash
// SHA-256 heksadesimal. Tiap method atomik; "dalam satu transaksi" berarti
// perubahan tetap di-commit walaupun method mengembalikan ErrReused.
type Store interface {
	ClientStore
	GrantStore

	// Cleanup menghapus data yang sudah tidak berguna; lihat CleanupResult.
	// unusedBefore: klien yang belum pernah dipakai, tidak punya grant, dan
	// dibuat sebelum waktu ini dihapus.
	Cleanup(ctx context.Context, now, unusedBefore time.Time) (CleanupResult, error)
}

// ClientStore menyimpan klien terdaftar.
type ClientStore interface {
	// CreateClient menyimpan klien. Bila sudah ada maxClients klien, satu klien
	// yang belum pernah dipakai dan tidak punya grant dihapus untuk memberi
	// tempat: yang tertua dari jaringan (IPv4, atau IPv6 /64) dengan klien
	// seperti itu terbanyak. Tidak ada = ErrClientLimit. Semuanya dalam satu
	// transaksi.
	CreateClient(ctx context.Context, c Client, maxClients int) error
	// GetClient: tidak ada = ErrNotFound.
	GetClient(ctx context.Context, id string) (Client, error)
	// TouchClient mengisi LastUsedAt. Klien tidak ada = nil.
	TouchClient(ctx context.Context, id string, at time.Time) error
}

// GrantStore menyimpan grant beserta kode dan token turunannya.
type GrantStore interface {
	// CreateGrant menyimpan grant dan kode otorisasinya dalam satu transaksi.
	CreateGrant(ctx context.Context, g Grant, code AuthCode) error

	// ConsumeCode menandai kode terpakai, dalam satu transaksi:
	//   - hash tidak ada, atau grant-nya milik klien lain: ErrNotFound, tanpa perubahan
	//   - sudah pernah dipakai: cabut grant (RevokedCodeReused) lalu ErrReused
	//   - grant sudah dicabut: ErrRevoked
	//   - selain itu: tandai terpakai, kembalikan grant dan kode
	// Kedaluwarsa TIDAK diperiksa di sini; pemanggil memeriksa ExpiresAt.
	ConsumeCode(ctx context.Context, codeHash, clientID string, now time.Time) (Grant, AuthCode, error)

	// CreateTokens menyimpan pasangan token pertama sebuah grant. Grant dicabut
	// = ErrRevoked, grant tidak ada = ErrNotFound; periksa dan simpan dalam
	// satu transaksi supaya pemakaian ulang kode yang bersamaan tidak lolos.
	CreateTokens(ctx context.Context, t TokenPair) error

	// FindRefresh membaca refresh token apa adanya, termasuk yang sudah
	// diputar, kedaluwarsa, atau grant-nya dicabut. Tidak ada = ErrNotFound.
	FindRefresh(ctx context.Context, refreshHash string) (Grant, TokenPair, error)

	// RotateRefresh mengganti refresh token lama dengan next, dalam satu transaksi:
	//   - hash tidak ada, atau grant-nya milik klien lain: ErrNotFound, tanpa perubahan
	//   - grant sudah dicabut: ErrRevoked
	//   - baru saja diputar (TokenPair.JustRotated): ErrJustRotated, tanpa perubahan
	//   - sudah pernah diputar: cabut grant (RevokedRefreshReused) lalu ErrReused
	//   - refresh token kedaluwarsa (RefreshExpiresAt <= now): ErrExpired
	//   - selain itu: isi RotatedAt baris lama dan simpan next
	// next.GrantID harus sama dengan grant token lama; bila tidak, error biasa.
	RotateRefresh(ctx context.Context, oldRefreshHash, clientID string, next TokenPair, now time.Time) error

	// FindAccess hanya mengembalikan access token yang masih berlaku. Tidak ada,
	// sudah diputar, kedaluwarsa (AccessExpiresAt <= now), atau grant dicabut
	// = ErrNotFound.
	FindAccess(ctx context.Context, accessHash string, now time.Time) (Grant, error)

	// RevokeToken mencabut grant pemilik access ATAU refresh token itu
	// (RevokedByClient). Tidak dikenal atau milik klien lain = nil tanpa perubahan.
	RevokeToken(ctx context.Context, tokenHash, clientID string, now time.Time) error

	// ListConnections mengembalikan grant yang belum dicabut dan masih punya
	// refresh token yang berlaku, terbaru dulu.
	ListConnections(ctx context.Context, now time.Time) ([]Connection, error)

	// RevokeGrant mencabut satu grant. Yang sudah dicabut tidak ditimpa. Tidak ada = nil.
	RevokeGrant(ctx context.Context, grantID, reason string, now time.Time) error

	// TouchGrant mengisi LastUsedAt, paling sering sekali per menit per grant.
	TouchGrant(ctx context.Context, grantID string, at time.Time) error
}

// CleanupResult adalah jumlah baris yang dihapus:
//   - Codes: ExpiresAt lebih dari 24 jam sebelum now. Kode terpakai disimpan
//     selama itu supaya pemakaian ulang masih terdeteksi.
//   - Tokens: RefreshExpiresAt <= now. Refresh token yang sudah diputar tetap
//     disimpan sampai masa berlakunya habis, juga untuk deteksi pemakaian ulang.
//   - Grants: tidak punya kode maupun token lagi.
//   - Clients: belum pernah dipakai, lihat Store.Cleanup.
type CleanupResult struct{ Codes, Tokens, Grants, Clients int64 }

// ---- Rahasia dan kebijakan (paket policy) ----

// Secrets membuat dan memeriksa rahasia.
type Secrets interface {
	// Generate mengembalikan prefix + 32 byte acak (crypto/rand) heksadesimal.
	Generate(prefix string) (string, error)
	// Hash adalah SHA-256 heksadesimal huruf kecil.
	Hash(secret string) string
	// Matches membandingkan secret dengan hash dalam waktu konstan; hash "" = false.
	Matches(secret, hash string) bool
	// ValidChallenge: code_challenge S256, tepat 43 karakter base64url.
	ValidChallenge(challenge string) bool
	// ValidVerifier: 43-128 karakter unreserved (RFC 7636 §4.1).
	ValidVerifier(verifier string) bool
	// VerifyPKCE: BASE64URL(SHA256(verifier)) == challenge, waktu konstan.
	VerifyPKCE(verifier, challenge string) bool
}

// Policy adalah aturan redirect, scope, dan resource.
type Policy interface {
	// AllowsRedirect: https + host persis di allowlist + tanpa port, userinfo,
	// fragment; http(s)://localhost, 127.0.0.1, [::1] (port bebas) hanya bila
	// Config.AllowLocalhostRedirects.
	AllowsRedirect(uri string) bool
	// RedirectOrigin: "scheme://host[:port]" dan "host[:port]" dari URI yang
	// lolos AllowsRedirect; selain itu ok = false.
	RedirectOrigin(uri string) (origin, host string, ok bool)
	// ResolveScope: kosong atau hanya offline_access = scope bawaan. Scope
	// lain = false. Hasilnya selalu Config.Scope.
	ResolveScope(requested string) (scope string, ok bool)
	// ResolveResource: kosong = Config.ResourceURL(). Nilai yang sama (scheme
	// dan host tanpa beda huruf besar, garis miring di akhir diabaikan) =
	// Config.ResourceURL(). Selain itu false.
	ResolveResource(requested string) (resource string, ok bool)
}

// ---- Klien (paket clients) ----

// ClientAuthenticator mengautentikasi klien di endpoint token dan revoke.
type ClientAuthenticator interface {
	// AuthenticateClient membaca header Basic atau r.PostForm (pemanggil sudah
	// memanggil ParseForm). Penolakan = *OAuthError; error lain = gangguan internal.
	AuthenticateClient(r *http.Request) (Client, error)
}

// ---- Halaman (paket pages) ----

// AuthorizePage adalah data halaman login + persetujuan.
type AuthorizePage struct {
	Request   AuthorizationRequest
	CSRFToken string
	Username  string // isian ulang setelah gagal; password tidak pernah diisi ulang
	Error     string // pesan untuk pengguna, "" = tidak ada
}

// PageRenderer menulis halaman HTML lengkap dengan status dan header keamanannya.
type PageRenderer interface {
	Authorize(w http.ResponseWriter, status int, p AuthorizePage)
	// Error menampilkan pesan tanpa form dan tanpa tautan ke redirect_uri.
	Error(w http.ResponseWriter, status int, message string)
}

// CSRF melindungi form halaman otorisasi (double submit cookie + HMAC).
type CSRF interface {
	// Issue memasang cookie bila perlu dan mengembalikan token untuk FieldCSRF.
	// Panggil sebelum menulis respons. binding = AuthorizationRequest.Binding().
	Issue(w http.ResponseWriter, r *http.Request, binding string) (token string, err error)
	// Verify memeriksa asal request, cookie, dan r.PostForm[FieldCSRF].
	// Gagal = ErrInvalidCSRF.
	Verify(r *http.Request, binding string) error
}

// ---- Token (paket tokens) ----

// AccessVerifier memeriksa access token di setiap request MCP.
type AccessVerifier interface {
	// VerifyAccess: token tidak berlaku, resource berbeda, atau akun tidak
	// berlaku lagi = ErrInvalidToken. Error lain = gangguan internal.
	VerifyAccess(ctx context.Context, token string) (Principal, error)
}

// ---- Batas laju dan IP (paket ratelimit, clientip) ----

// Bucket adalah jenis batas laju.
type Bucket string

const (
	BucketRegister Bucket = "register" // kunci: IP
	BucketLogin    Bucket = "login"    // kunci: IP
	BucketToken    Bucket = "token"    // kunci: IP; token dan revoke
	BucketMCP      Bucket = "mcp"      // kunci: Principal.GrantID
)

// Limit adalah jumlah permintaan per jangka waktu.
type Limit struct {
	Max int
	Per time.Duration
}

// DefaultLimits adalah batas bawaan.
func DefaultLimits() map[Bucket]Limit {
	return map[Bucket]Limit{
		BucketRegister: {10, time.Minute},
		BucketLogin:    {5, time.Minute},
		BucketToken:    {60, time.Minute},
		BucketMCP:      {120, time.Minute},
	}
}

// RateLimiter aman dipakai bersamaan.
type RateLimiter interface {
	// Allow mencatat satu percobaan. ok = false berarti batas terlampaui;
	// retryAfter > 0 adalah waktu tunggunya. Bucket tanpa Limit = ditolak.
	Allow(b Bucket, key string) (ok bool, retryAfter time.Duration)
	// Reset menghapus hitungan, mis. setelah login berhasil.
	Reset(b Bucket, key string)
}

// ClientIPResolver menentukan IP klien di belakang reverse proxy.
type ClientIPResolver interface {
	// ClientIP mengembalikan IP tanpa port. Tidak pernah "".
	ClientIP(r *http.Request) string
}
