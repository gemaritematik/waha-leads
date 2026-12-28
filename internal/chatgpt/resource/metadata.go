package resource

import (
	"net/http"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// resourceMetadata adalah isi metadata protected resource (RFC 9728 §2).
type resourceMetadata struct {
	Resource               string   `json:"resource"`
	AuthorizationServers   []string `json:"authorization_servers"`
	ScopesSupported        []string `json:"scopes_supported"`
	BearerMethodsSupported []string `json:"bearer_methods_supported"`
	ResourceName           string   `json:"resource_name,omitempty"`
}

// serverMetadata adalah isi metadata authorization server (RFC 8414 §2).
type serverMetadata struct {
	Issuer                 string   `json:"issuer"`
	AuthorizationEndpoint  string   `json:"authorization_endpoint"`
	TokenEndpoint          string   `json:"token_endpoint"`
	RegistrationEndpoint   string   `json:"registration_endpoint"`
	RevocationEndpoint     string   `json:"revocation_endpoint"`
	ScopesSupported        []string `json:"scopes_supported"`
	ResponseTypesSupported []string `json:"response_types_supported"`
	ResponseModesSupported []string `json:"response_modes_supported"`
	GrantTypesSupported    []string `json:"grant_types_supported"`
	CodeChallengeMethods   []string `json:"code_challenge_methods_supported"`
	TokenAuthMethods       []string `json:"token_endpoint_auth_methods_supported"`
	RevocationAuthMethods  []string `json:"revocation_endpoint_auth_methods_supported"`
	IssParameterSupported  bool     `json:"authorization_response_iss_parameter_supported"` // RFC 9207
}

// NewResourceMetadata melayani metadata protected resource (RFC 9728).
func NewResourceMetadata(cfg core.Config) http.Handler {
	return metadataHandler(resourceMetadata{
		Resource:               cfg.ResourceURL(),
		AuthorizationServers:   []string{cfg.Issuer},
		ScopesSupported:        []string{cfg.Scope},
		BearerMethodsSupported: []string{"header"},
		ResourceName:           cfg.Title,
	})
}

// NewServerMetadata melayani metadata authorization server (RFC 8414).
func NewServerMetadata(cfg core.Config) http.Handler {
	return metadataHandler(serverMetadata{
		Issuer:                 cfg.Issuer,
		AuthorizationEndpoint:  cfg.URL(core.PathAuthorize),
		TokenEndpoint:          cfg.URL(core.PathToken),
		RegistrationEndpoint:   cfg.URL(core.PathRegister),
		RevocationEndpoint:     cfg.URL(core.PathRevoke),
		ScopesSupported:        []string{cfg.Scope},
		ResponseTypesSupported: []string{"code"},
		ResponseModesSupported: []string{"query"},
		GrantTypesSupported:    core.GrantTypes(),
		CodeChallengeMethods:   []string{"S256"},
		TokenAuthMethods:       core.AuthMethods(),
		RevocationAuthMethods:  core.AuthMethods(),
		IssParameterSupported:  true,
	})
}

// metadataHandler menyajikan dokumen tetap: isinya hanya dari Config, tidak
// pernah dari request (path maupun header Host).
func metadataHandler(doc any) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			core.WriteMethodNotAllowed(w, http.MethodGet, http.MethodHead)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=300")
		core.WriteJSON(w, http.StatusOK, doc)
	})
}
