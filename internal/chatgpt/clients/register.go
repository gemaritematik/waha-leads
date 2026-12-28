package clients

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

const (
	maxRegisterBody  = 64 << 10
	maxRedirectURIs  = 5
	maxClientNameLen = 120 // karakter, bukan byte
)

// registration adalah jawaban RFC 7591 §3.2.1. ClientSecret hanya pernah
// dikirim di sini; setelahnya server cuma menyimpan hash-nya.
type registration struct {
	ClientID              string   `json:"client_id"`
	ClientIDIssuedAt      int64    `json:"client_id_issued_at"`
	ClientSecret          string   `json:"client_secret,omitempty"`
	ClientSecretExpiresAt *int64   `json:"client_secret_expires_at,omitempty"` // 0 = tidak kedaluwarsa
	ClientName            string   `json:"client_name,omitempty"`
	RedirectURIs          []string `json:"redirect_uris"`
	GrantTypes            []string `json:"grant_types"`
	ResponseTypes         []string `json:"response_types"`
	AuthMethod            string   `json:"token_endpoint_auth_method"`
}

// metadata adalah kiriman klien yang sudah divalidasi.
type metadata struct {
	name         string
	redirectURIs []string
	authMethod   string
}

// RegisterHandler melayani core.PathRegister.
func (s *Service) RegisterHandler() http.Handler { return http.HandlerFunc(s.serveRegister) }

func (s *Service) serveRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		core.WriteMethodNotAllowed(w, http.MethodPost)
		return
	}
	ip := s.d.ClientIP.ClientIP(r)
	if ok, retry := s.d.Limiter.Allow(core.BucketRegister, ip); !ok {
		s.d.Log.Warn("chatgpt: registrasi klien kena batas laju", "ip", ip)
		core.WriteOAuthError(w, core.ErrTooManyRequests(retry))
		return
	}

	res, err := s.register(w, r, ip)
	if err != nil {
		var oe *core.OAuthError
		if errors.As(err, &oe) {
			// Description selalu teks tetap, tidak memuat kiriman klien.
			s.d.Log.Warn("chatgpt: registrasi klien ditolak", "ip", ip, "alasan", oe.Description)
		} else {
			s.d.Log.Error("chatgpt: registrasi klien gagal", "ip", ip, "err", err)
		}
		core.WriteOAuthError(w, err)
		return
	}
	s.d.Log.Info("chatgpt: klien terdaftar", "client_id", res.ClientID, "ip", ip)
	core.WriteJSON(w, http.StatusCreated, res)
}

func (s *Service) register(w http.ResponseWriter, r *http.Request, ip string) (*registration, error) {
	body, err := readJSON(w, r)
	if err != nil {
		return nil, err
	}
	m, err := s.parseMetadata(body)
	if err != nil {
		return nil, err
	}

	id, err := s.d.Secrets.Generate(core.PrefixClient)
	if err != nil {
		return nil, fmt.Errorf("membuat client_id: %w", err)
	}
	now := s.d.Now()
	c := core.Client{
		ID: id, Name: m.name, RedirectURIs: m.redirectURIs, AuthMethod: m.authMethod,
		RegisteredIP: ip, CreatedAt: now,
	}
	res := &registration{
		ClientID: id, ClientIDIssuedAt: now.Unix(), ClientName: m.name, RedirectURIs: m.redirectURIs,
		GrantTypes: core.GrantTypes(), ResponseTypes: []string{"code"}, AuthMethod: m.authMethod,
	}
	if m.authMethod != core.AuthMethodNone {
		secret, err := s.d.Secrets.Generate(core.PrefixClientSecret)
		if err != nil {
			return nil, fmt.Errorf("membuat client_secret: %w", err)
		}
		c.SecretHash = s.d.Secrets.Hash(secret)
		res.ClientSecret, res.ClientSecretExpiresAt = secret, new(int64)
	}

	err = s.d.Store.CreateClient(r.Context(), c, s.d.Config.MaxClients, now.Add(-s.d.Config.ClientEvictAge))
	if errors.Is(err, core.ErrClientLimit) {
		return nil, core.ErrUnavailable()
	}
	if err != nil {
		return nil, fmt.Errorf("menyimpan klien: %w", err)
	}
	return res, nil
}

// readJSON membaca badan sebagai objek JSON. Dipakai map, bukan struct, karena
// encoding/json mencocokkan nama field struct tanpa membedakan huruf besar.
func readJSON(w http.ResponseWriter, r *http.Request) (map[string]json.RawMessage, error) {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		return nil, core.ErrInvalidClientMetadata("Content-Type wajib application/json.")
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRegisterBody))
	if err != nil {
		return nil, core.ErrInvalidClientMetadata("Badan permintaan terlalu besar atau tidak terbaca.")
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil || body == nil {
		return nil, core.ErrInvalidClientMetadata("Badan permintaan wajib berupa objek JSON.")
	}
	return body, nil
}

func (s *Service) parseMetadata(body map[string]json.RawMessage) (metadata, error) {
	var (
		m                       metadata
		uris, grants, responses []string
		errType                 = core.ErrInvalidClientMetadata("Tipe data metadata klien salah.")
		fields                  = map[string]any{
			"redirect_uris":              &uris,
			"token_endpoint_auth_method": &m.authMethod,
			"grant_types":                &grants,
			"response_types":             &responses,
			"client_name":                &m.name,
		}
	)
	for name, dst := range fields {
		// Field null dibiarkan kosong oleh Unmarshal, jadi sama dengan tidak dikirim.
		if raw, ok := body[name]; ok && json.Unmarshal(raw, dst) != nil {
			return metadata{}, errType
		}
	}

	if len(uris) == 0 || len(uris) > maxRedirectURIs {
		return metadata{}, core.ErrInvalidClientMetadata("redirect_uris wajib berisi 1 sampai 5 URL.")
	}
	for _, u := range uris {
		if !s.d.Policy.AllowsRedirect(u) {
			return metadata{}, core.ErrInvalidRedirectURI("redirect_uri tidak diizinkan untuk server ini.")
		}
		if !slices.Contains(m.redirectURIs, u) {
			m.redirectURIs = append(m.redirectURIs, u)
		}
	}
	if m.authMethod == "" {
		m.authMethod = core.AuthMethodNone
	}
	if !slices.Contains(core.AuthMethods(), m.authMethod) {
		return metadata{}, core.ErrInvalidClientMetadata("token_endpoint_auth_method tidak didukung.")
	}
	if !subset(grants, core.GrantTypes()) {
		return metadata{}, core.ErrInvalidClientMetadata("Hanya grant authorization_code dan refresh_token yang didukung.")
	}
	if !subset(responses, []string{"code"}) {
		return metadata{}, core.ErrInvalidClientMetadata("Hanya response_type code yang didukung.")
	}
	m.name = cleanName(m.name)
	return m, nil
}

func subset(got, allowed []string) bool {
	return !slices.ContainsFunc(got, func(v string) bool { return !slices.Contains(allowed, v) })
}

// htmlTag juga mencakup tag yang tidak ditutup sampai akhir teks. "<" yang
// diikuti spasi bukan tag.
var htmlTag = regexp.MustCompile(`<[^\s>][^>]*(>|$)`)

// cleanName membersihkan client_name, yang tampil di halaman persetujuan.
// Kategori Cf memuat pengatur arah teks (bidi) dan karakter tak terlihat yang
// bisa dipakai menyamarkan nama.
func cleanName(name string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.In(r, unicode.Cc, unicode.Cf):
			return -1
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(htmlTag.ReplaceAllString(name, "")), " ")
	if rs := []rune(name); len(rs) > maxClientNameLen {
		name = strings.TrimSpace(string(rs[:maxClientNameLen]))
	}
	return name
}
