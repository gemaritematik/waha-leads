package core

import (
	"net/netip"
	"time"
)

// Path yang dipasang connector. Semuanya tepat (tanpa subtree dan tanpa method)
// supaya tidak bentrok dengan /mcp, /mcp/admin, /mcp/k/{token}, dan
// /mcp/admin/k/{token}. Method diperiksa di handler masing-masing.
const (
	PathMCP       = "/mcp/chatgpt"
	PathRegister  = "/mcp/oauth/register"
	PathAuthorize = "/mcp/oauth/authorize"
	PathToken     = "/mcp/oauth/token"
	PathRevoke    = "/mcp/oauth/revoke"

	PathResourceMetadata    = "/.well-known/oauth-protected-resource"
	PathResourceMetadataMCP = PathResourceMetadata + PathMCP
	PathServerMetadata      = "/.well-known/oauth-authorization-server"
	PathServerMetadataMCP   = PathServerMetadata + PathMCP
)

// Paths adalah semua path milik connector, untuk Mount dan mode 503.
func Paths() []string {
	return []string{
		PathMCP, PathRegister, PathAuthorize, PathToken, PathRevoke,
		PathResourceMetadata, PathResourceMetadataMCP, PathServerMetadata, PathServerMetadataMCP,
	}
}

// Nilai bawaan.
const (
	DefaultScope           = "leads"
	DefaultAuthCodeTTL     = 5 * time.Minute
	DefaultFormTTL         = 10 * time.Minute
	DefaultAccessTokenTTL  = time.Hour
	DefaultRefreshTokenTTL = 30 * 24 * time.Hour
	DefaultUnusedClientTTL = 24 * time.Hour
	DefaultMaxClients      = 500
	DefaultClientEvictAge  = 15 * time.Minute
)

// Config sudah divalidasi dan dinormalkan (chatgpt.LoadConfig). Paket kerja
// memakainya apa adanya dan tidak membaca environment.
type Config struct {
	// Issuer: origin publik tanpa garis miring di akhir, mis. https://leads.example.com.
	Issuer string
	// Title: nama layanan di halaman login dan metadata resource.
	Title string
	// Permissions: kalimat "aplikasi ini dapat ..." di halaman persetujuan.
	Permissions []string
	// Scope: satu-satunya scope.
	Scope string

	// RedirectHosts: host redirect_uri (huruf kecil, tanpa port) yang boleh dipakai.
	RedirectHosts []string
	// AllowLocalhostRedirects: hanya untuk uji lokal.
	AllowLocalhostRedirects bool

	AuthCodeTTL     time.Duration
	FormTTL         time.Duration
	AccessTokenTTL  time.Duration
	RefreshTokenTTL time.Duration
	UnusedClientTTL time.Duration
	MaxClients      int
	// ClientEvictAge: saat jumlah klien penuh, klien tak terpakai yang lebih tua
	// dari ini boleh digusur. Cukup lama untuk menyelesaikan satu penyambungan.
	ClientEvictAge time.Duration

	// TrustedProxies: alamat proxy yang X-Forwarded-For-nya dipercaya.
	TrustedProxies []netip.Prefix
}

// ResourceURL adalah identitas resource MCP (RFC 8707), sekaligus URL yang
// dimasukkan pemilik di ChatGPT.
func (c Config) ResourceURL() string { return c.Issuer + PathMCP }

// URL menyusun URL publik dari salah satu konstanta Path.
func (c Config) URL(path string) string { return c.Issuer + path }

// ResourceMetadataURL dipakai di header WWW-Authenticate (RFC 9728).
func (c Config) ResourceMetadataURL() string { return c.Issuer + PathResourceMetadataMCP }

// Clock memungkinkan tes mengatur waktu.
type Clock func() time.Time
