package core

import (
	"errors"
	"net/http"
	"time"
)

// Error dari Store.
var (
	ErrNotFound = errors.New("chatgpt: tidak ditemukan")
	ErrRevoked  = errors.New("chatgpt: grant sudah dicabut")
	ErrExpired  = errors.New("chatgpt: sudah kedaluwarsa")
	ErrReused   = errors.New("chatgpt: sudah pernah dipakai, grant dicabut")
	// ErrJustRotated: refresh token baru saja diputar; ditolak, grant tetap hidup.
	ErrJustRotated = errors.New("chatgpt: refresh token baru saja diputar")
	ErrClientLimit = errors.New("chatgpt: jumlah klien mencapai batas")
)

// Error dari UserAuthenticator dan AccessVerifier. Error lain berarti gangguan
// internal (jawab 5xx), bukan penolakan.
var (
	ErrInvalidCredentials = errors.New("chatgpt: username atau password salah")
	ErrUserInvalid        = errors.New("chatgpt: akun tidak berlaku lagi")
	ErrInvalidToken       = errors.New("chatgpt: access token tidak valid")
)

// ErrInvalidCSRF: form kedaluwarsa, cookie hilang, atau token tidak cocok.
var ErrInvalidCSRF = errors.New("chatgpt: token form tidak valid")

// OAuthError adalah error yang dikirim apa adanya ke klien (RFC 6749 §5.2,
// RFC 7591 §3.2.2). Description tidak boleh memuat rahasia maupun nilai kiriman
// klien, dan hanya boleh ASCII tanpa tanda kutip ganda dan backslash.
type OAuthError struct {
	Code        string
	Description string
	Status      int
	RetryAfter  time.Duration // > 0 = kirim header Retry-After
}

func (e *OAuthError) Error() string { return e.Code + ": " + e.Description }

func ErrInvalidRequest(desc string) *OAuthError {
	return &OAuthError{Code: "invalid_request", Description: desc, Status: http.StatusBadRequest}
}

// ErrInvalidClient sengaja tanpa rincian supaya tidak membocorkan sebabnya.
func ErrInvalidClient() *OAuthError {
	return &OAuthError{Code: "invalid_client", Description: "Autentikasi klien gagal.", Status: http.StatusUnauthorized}
}

func ErrInvalidGrant(desc string) *OAuthError {
	return &OAuthError{Code: "invalid_grant", Description: desc, Status: http.StatusBadRequest}
}

func ErrInvalidScope(desc string) *OAuthError {
	return &OAuthError{Code: "invalid_scope", Description: desc, Status: http.StatusBadRequest}
}

func ErrInvalidTarget(desc string) *OAuthError {
	return &OAuthError{Code: "invalid_target", Description: desc, Status: http.StatusBadRequest}
}

func ErrUnsupportedGrantType() *OAuthError {
	return &OAuthError{Code: "unsupported_grant_type", Description: "grant_type tidak didukung.", Status: http.StatusBadRequest}
}

func ErrInvalidRedirectURI(desc string) *OAuthError {
	return &OAuthError{Code: "invalid_redirect_uri", Description: desc, Status: http.StatusBadRequest}
}

func ErrInvalidClientMetadata(desc string) *OAuthError {
	return &OAuthError{Code: "invalid_client_metadata", Description: desc, Status: http.StatusBadRequest}
}

// ErrTooManyRequests untuk endpoint JSON yang kena batas laju.
func ErrTooManyRequests(retry time.Duration) *OAuthError {
	return &OAuthError{Code: "temporarily_unavailable", Description: "Terlalu banyak permintaan. Coba lagi nanti.", Status: http.StatusTooManyRequests, RetryAfter: retry}
}

func ErrUnavailable() *OAuthError {
	return &OAuthError{Code: "temporarily_unavailable", Description: "Layanan sedang tidak tersedia.", Status: http.StatusServiceUnavailable}
}

// ErrServer untuk gangguan internal; penyebab aslinya hanya masuk log.
func ErrServer() *OAuthError {
	return &OAuthError{Code: "server_error", Description: "Terjadi gangguan di server.", Status: http.StatusInternalServerError}
}
