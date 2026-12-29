package main

import (
	"net/http"
	"strconv"
)

// ---- Intelijen leads, pemakaian AI, dan audit log ----

func (a *App) InsightStatus() (any, error) {
	var out any
	return out, a.call(http.MethodGet, "/api/insights", nil, &out)
}

func (a *App) SetInsightConfig(cfg map[string]any) (any, error) {
	var out any
	return out, a.call(http.MethodPut, "/api/insights/config", cfg, &out)
}

func (a *App) LeadInsight(id int64) (any, error) {
	var out any
	return out, a.call(http.MethodGet, idPath("/api/leads/", id, "/insight"), nil, &out)
}

func (a *App) AnalyzeLead(id int64) (any, error) {
	var out any
	return out, a.slow(http.MethodPost, idPath("/api/leads/", id, "/insight"), nil, &out)
}

func (a *App) SaveMemory(id int64, summary string, facts []map[string]string) error {
	return a.call(http.MethodPut, idPath("/api/leads/", id, "/memory"), map[string]any{"summary": summary, "facts": facts}, nil)
}

func (a *App) ResolveHandover(id int64) error {
	return a.call(http.MethodPost, idPath("/api/leads/", id, "/handover/done"), nil, nil)
}

func (a *App) AIUsage(days int) (any, error) {
	var out any
	return out, a.call(http.MethodGet, "/api/ai/usage?days="+strconv.Itoa(days), nil, &out)
}

func (a *App) AuditLog(before int64) (any, error) {
	var out any
	return out, a.call(http.MethodGet, "/api/audit?before="+strconv.FormatInt(before, 10), nil, &out)
}
