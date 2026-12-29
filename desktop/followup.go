package main

import (
	"net/http"
	"strconv"
	"time"
)

// ---- Penyedia AI, persona, dan auto follow up ----

func idPath(prefix string, id int64, suffix string) string {
	return prefix + strconv.FormatInt(id, 10) + suffix
}

// slow: seperti call, dengan batas waktu lebih panjang karena menunggu jawaban AI.
func (a *App) slow(method, path string, body, out any) error {
	a.mu.Lock()
	b := &App{http: &http.Client{Timeout: 2 * time.Minute, Transport: a.http.Transport}, baseURL: a.baseURL, token: a.token}
	a.mu.Unlock()
	return b.call(method, path, body, out)
}

// saveByID: PUT kalau isiannya punya id, selain itu POST.
func (a *App) saveByID(path string, in map[string]any) (any, error) {
	var out any
	if id, _ := in["id"].(float64); id > 0 {
		return out, a.slow(http.MethodPut, idPath(path+"/", int64(id), ""), in, &out)
	}
	return out, a.slow(http.MethodPost, path, in, &out)
}

func (a *App) AIProviders() (any, error) {
	var out any
	return out, a.call(http.MethodGet, "/api/ai/providers", nil, &out)
}

func (a *App) SaveAI(in map[string]any) (any, error) { return a.saveByID("/api/ai/providers", in) }

func (a *App) DeleteAI(id int64) error {
	return a.call(http.MethodDelete, idPath("/api/ai/providers/", id, ""), nil, nil)
}

func (a *App) TestAI(id int64) (any, error) {
	var out any
	return out, a.slow(http.MethodPost, idPath("/api/ai/providers/", id, "/test"), nil, &out)
}

func (a *App) SetMainAI(id int64) (any, error) {
	var out any
	return out, a.slow(http.MethodPost, idPath("/api/ai/providers/", id, "/main"), nil, &out)
}

func (a *App) AIModels(in map[string]any) (any, error) {
	var out any
	return out, a.slow(http.MethodPost, "/api/ai/models", in, &out)
}

func (a *App) Personas() (any, error) {
	var out any
	return out, a.call(http.MethodGet, "/api/personas", nil, &out)
}

func (a *App) SavePersona(in map[string]any) (any, error) { return a.saveByID("/api/personas", in) }

func (a *App) DeletePersona(id int64) error {
	return a.call(http.MethodDelete, idPath("/api/personas/", id, ""), nil, nil)
}

func (a *App) TryPersona(in map[string]any) (any, error) {
	var out any
	return out, a.slow(http.MethodPost, "/api/persona-preview", in, &out)
}

func (a *App) FollowUpStatus() (any, error) {
	var out any
	return out, a.call(http.MethodGet, "/api/followup", nil, &out)
}

func (a *App) SetFollowUp(cfg map[string]any) (any, error) {
	var out any
	return out, a.call(http.MethodPut, "/api/followup", cfg, &out)
}

func (a *App) ApproveFollowUp(id int64, body string) error {
	return a.call(http.MethodPost, idPath("/api/followup/drafts/", id, "/approve"), map[string]string{"body": body}, nil)
}

func (a *App) DiscardFollowUp(id int64) error {
	return a.call(http.MethodPost, idPath("/api/followup/drafts/", id, "/discard"), nil, nil)
}
