package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Auto follow up: penyedia AI, persona, dan draft per leads.
//
// Tiap draft menyimpan anchor = last_outbound_at leads saat ditulis. Satu
// anchor hanya punya satu draft, jadi draft yang dibuang tidak ditulis ulang
// terus-menerus; seri baru jalan lagi setelah ada pesan keluar yang baru.
const followUpSchema = `
CREATE TABLE IF NOT EXISTS ai_providers (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	name        TEXT NOT NULL UNIQUE COLLATE NOCASE,
	kind        TEXT NOT NULL,
	base_url    TEXT NOT NULL,
	api_key_enc TEXT NOT NULL DEFAULT '',
	model       TEXT NOT NULL,
	main        INTEGER NOT NULL DEFAULT 0,
	checked_at  INTEGER NOT NULL DEFAULT 0,
	latency_ms  INTEGER NOT NULL DEFAULT 0,
	error       TEXT NOT NULL DEFAULT '',
	created_at  INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS personas (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	name         TEXT NOT NULL UNIQUE COLLATE NOCASE,
	instructions TEXT NOT NULL,
	facts        TEXT NOT NULL DEFAULT '',
	updated_at   INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS followups (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	lead_id    INTEGER NOT NULL REFERENCES leads(id) ON DELETE CASCADE,
	anchor     INTEGER NOT NULL,
	step       INTEGER NOT NULL,
	body       TEXT NOT NULL,
	status     TEXT NOT NULL,
	reason     TEXT NOT NULL DEFAULT '',
	provider   TEXT NOT NULL DEFAULT '',
	model      TEXT NOT NULL DEFAULT '',
	persona    TEXT NOT NULL DEFAULT '',
	manual     INTEGER NOT NULL DEFAULT 0, -- 1 = disetujui admin, 0 = otomatis
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	UNIQUE (lead_id, anchor)
);
CREATE INDEX IF NOT EXISTS followups_status ON followups(status, id);
UPDATE followups SET status = 'uncertain', reason = 'Server berhenti saat mengirim; cek chatnya.' WHERE status = 'sending';
`

// migrateFollowUps menambah kolom manual. Draft lama yang penyetujunya tidak
// tercatat dianggap disetujui otomatis, jadi ditinjau lagi di mode Tinjau dulu.
func migrateFollowUps(db *sql.DB) error {
	var have int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('followups') WHERE name = 'manual'`).Scan(&have); err != nil || have > 0 {
		return err
	}
	_, err := db.Exec(`ALTER TABLE followups ADD COLUMN manual INTEGER NOT NULL DEFAULT 0`)
	return err
}

// FollowUpKey: kunci pengaturan auto follow up di tabel settings.
const FollowUpKey = "followup"

// followAuto: mode Kirim otomatis sedang dipakai. Dibaca di perintah SQL yang
// sama dengan perubahan statusnya, jadi tidak bisa memakai pengaturan lama.
const followAuto = `COALESCE((SELECT json_extract(value, '$.auto') FROM settings WHERE key = '` + FollowUpKey + `'), 0) = 1`

// followOn: auto follow up sedang menyala.
const followOn = `COALESCE((SELECT json_extract(value, '$.enabled') FROM settings WHERE key = '` + FollowUpKey + `'), 0) = 1`

// Status draft follow up.
const (
	FollowReview    = "review"    // menunggu ditinjau
	FollowApproved  = "approved"  // menunggu giliran kirim
	FollowSending   = "sending"   // sedang dikirim
	FollowSent      = "sent"      // terkirim
	FollowDiscarded = "discarded" // dibuang admin atau tidak lagi layak
	FollowUncertain = "uncertain" // hasil kirim tidak pasti
)

// ---- Penyedia AI ----

type AIProvider struct {
	ID        int64
	Name      string
	Kind      string
	BaseURL   string
	APIKeyEnc string
	Model     string
	Main      bool
	CheckedAt int64
	LatencyMS int64
	Error     string
	// Harga USD per 1 juta token; nil = belum diisi, biaya tidak dihitung.
	PriceIn, PriceOut *float64
}

const aiCols = `id, name, kind, base_url, api_key_enc, model, main, checked_at, latency_ms, error, price_in, price_out`

func scanAI(r interface{ Scan(...any) error }) (*AIProvider, error) {
	var p AIProvider
	err := r.Scan(&p.ID, &p.Name, &p.Kind, &p.BaseURL, &p.APIKeyEnc, &p.Model, &p.Main, &p.CheckedAt, &p.LatencyMS, &p.Error, &p.PriceIn, &p.PriceOut)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &p, err
}

func (s *Store) ListAIProviders(ctx context.Context) ([]AIProvider, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+aiCols+` FROM ai_providers ORDER BY main DESC, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AIProvider{}
	for rows.Next() {
		p, err := scanAI(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Store) GetAIProvider(ctx context.Context, id int64) (*AIProvider, error) {
	return scanAI(s.db.QueryRowContext(ctx, `SELECT `+aiCols+` FROM ai_providers WHERE id = ?`, id))
}

// MainAIProvider: penyedia yang menulis draft. ErrNotFound kalau belum ada.
func (s *Store) MainAIProvider(ctx context.Context) (*AIProvider, error) {
	return scanAI(s.db.QueryRowContext(ctx, `SELECT `+aiCols+` FROM ai_providers WHERE main = 1`))
}

func nameTaken(err error, what string) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return errors.New("nama " + what + " sudah dipakai")
	}
	return err
}

// SaveAIProvider membuat (ID 0) atau mengubah penyedia. Yang pertama jadi utama.
func (s *Store) SaveAIProvider(ctx context.Context, p AIProvider) (int64, error) {
	if p.ID == 0 {
		r, err := s.db.ExecContext(ctx, `INSERT INTO ai_providers (name, kind, base_url, api_key_enc, model, price_in, price_out, main, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, NOT EXISTS (SELECT 1 FROM ai_providers WHERE main = 1), ?)`,
			p.Name, p.Kind, p.BaseURL, p.APIKeyEnc, p.Model, p.PriceIn, p.PriceOut, time.Now().Unix())
		if err != nil {
			return 0, nameTaken(err, "penyedia")
		}
		return r.LastInsertId()
	}
	r, err := s.db.ExecContext(ctx, `UPDATE ai_providers SET name=?, kind=?, base_url=?, api_key_enc=?, model=?, price_in=?, price_out=? WHERE id=?`,
		p.Name, p.Kind, p.BaseURL, p.APIKeyEnc, p.Model, p.PriceIn, p.PriceOut, p.ID)
	if err != nil {
		return 0, nameTaken(err, "penyedia")
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return 0, ErrNotFound
	}
	return p.ID, nil
}

// SetAIModel mengganti model. Harga token berlaku per model, jadi ikut dikosongkan.
func (s *Store) SetAIModel(ctx context.Context, id int64, model string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE ai_providers SET
		price_in = CASE WHEN model = ? THEN price_in END, price_out = CASE WHEN model = ? THEN price_out END, model = ?
		WHERE id = ?`, model, model, model, id)
	return err
}

func (s *Store) SetMainAIProvider(ctx context.Context, id int64) error {
	if _, err := s.GetAIProvider(ctx, id); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE ai_providers SET main = (id = ?)`, id)
	return err
}

// SetAIHealth mencatat hasil pemakaian atau tes terakhir. msg kosong = sehat.
func (s *Store) SetAIHealth(ctx context.Context, id int64, at time.Time, latency time.Duration, msg string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE ai_providers SET checked_at=?, latency_ms=?, error=? WHERE id=?`,
		at.Unix(), latency.Milliseconds(), msg, id)
	return err
}

func (s *Store) DeleteAIProvider(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM ai_providers WHERE id = ?`, id)
	return err
}

// ---- Persona ----

type Persona struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Instructions string `json:"instructions"`
	Facts        string `json:"facts"`
	UpdatedAt    int64  `json:"updated_at"`
}

const maxPersonaText = 8000

// Clean merapikan dan memeriksa isian persona.
func (p *Persona) Clean() error {
	p.Name, p.Instructions, p.Facts = strings.TrimSpace(p.Name), strings.TrimSpace(p.Instructions), strings.TrimSpace(p.Facts)
	switch {
	case p.Name == "" || p.Instructions == "":
		return errors.New("nama dan instruksi persona wajib diisi")
	case len([]rune(p.Name)) > 60:
		return errors.New("nama persona maksimal 60 karakter")
	case len([]rune(p.Instructions)) > maxPersonaText || len([]rune(p.Facts)) > maxPersonaText:
		return errors.New("instruksi dan fakta masing-masing maksimal 8000 karakter")
	}
	return nil
}

func scanPersona(r interface{ Scan(...any) error }) (*Persona, error) {
	var p Persona
	err := r.Scan(&p.ID, &p.Name, &p.Instructions, &p.Facts, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &p, err
}

func (s *Store) ListPersonas(ctx context.Context) ([]Persona, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, instructions, facts, updated_at FROM personas ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Persona{}
	for rows.Next() {
		p, err := scanPersona(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Store) GetPersona(ctx context.Context, id int64) (*Persona, error) {
	return scanPersona(s.db.QueryRowContext(ctx, `SELECT id, name, instructions, facts, updated_at FROM personas WHERE id = ?`, id))
}

func (s *Store) PersonaByName(ctx context.Context, name string) (*Persona, error) {
	return scanPersona(s.db.QueryRowContext(ctx, `SELECT id, name, instructions, facts, updated_at FROM personas WHERE name = ?`, strings.TrimSpace(name)))
}

func (s *Store) SavePersona(ctx context.Context, p Persona) (*Persona, error) {
	if err := p.Clean(); err != nil {
		return nil, err
	}
	p.UpdatedAt = time.Now().Unix()
	if p.ID == 0 {
		r, err := s.db.ExecContext(ctx, `INSERT INTO personas (name, instructions, facts, updated_at) VALUES (?, ?, ?, ?)`, p.Name, p.Instructions, p.Facts, p.UpdatedAt)
		if err != nil {
			return nil, nameTaken(err, "persona")
		}
		p.ID, err = r.LastInsertId()
		return &p, err
	}
	r, err := s.db.ExecContext(ctx, `UPDATE personas SET name=?, instructions=?, facts=?, updated_at=? WHERE id=?`, p.Name, p.Instructions, p.Facts, p.UpdatedAt, p.ID)
	if err != nil {
		return nil, nameTaken(err, "persona")
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return &p, nil
}

func (s *Store) DeletePersona(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM personas WHERE id = ?`, id)
	return err
}

// ---- Draft follow up ----

type FollowUp struct {
	ID        int64  `json:"id"`
	LeadID    int64  `json:"lead_id"`
	Anchor    int64  `json:"-"`
	Step      int    `json:"step"`
	Body      string `json:"body"`
	Status    string `json:"status"`
	Reason    string `json:"reason,omitempty"`
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	Persona   string `json:"persona"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
	// Dari leads-nya.
	Name    string `json:"name"`
	Phone   string `json:"phone"`
	Label   string `json:"label"`
	Server  string `json:"server"`
	Session string `json:"session"`
}

// FollowScopes: status leads yang ikut untuk tiap pilihan.
var FollowScopes = map[string]string{
	"semua":       `status IN ('sudah_dichat','membalas','minat')`,
	"belum_balas": `status IN ('sudah_dichat','membalas')`,
	"minat":       `status = 'minat'`,
}

// followable: pesan terakhir dari kita, dipegang satu nomor, tidak STOP, dan
// tidak dijadwalkan manual ke tanggal mendatang (? = hari ini).
const followable = `last_outbound_at > 0 AND last_outbound_at > last_inbound_at AND wa_session != ''
	AND wa_check != 'invalid' AND (next_followup = '' OR next_followup <= ?) AND ` + notOptedOut

// FollowFilter: leads yang ikut auto follow up.
type FollowFilter struct {
	Scope string // kunci FollowScopes
	// Inbound: ikutkan kontak yang tercatat hanya karena mengirim pesan duluan.
	// Tanpa ini mereka dilewati (kecuali ditandai minat), karena bisa saja chat
	// pribadi di nomor yang sama.
	Inbound bool
}

func (f FollowFilter) cond() (string, error) {
	c, ok := FollowScopes[f.Scope]
	if !ok {
		return "", errors.New("pilihan leads tidak dikenal")
	}
	if !f.Inbound {
		c += ` AND (source != 'whatsapp_masuk' OR status = 'minat')`
	}
	return c, nil
}

// followStep: jumlah follow up yang sudah terkirim sejak kontak terakhir membalas.
const followStep = `(SELECT COUNT(*) FROM followups f WHERE f.lead_id = leads.id
	AND f.status IN ('sent','uncertain') AND f.anchor > leads.last_inbound_at)`

// DueFollowUp: leads berikutnya yang waktunya di-follow up, beserta urutannya
// (mulai 1). gaps = jeda hari sebelum follow up ke-1, ke-2, dst. Leads yang
// pesan terakhirnya lebih lama dari maxAge hari, atau dipegang nomor di luar
// accs, dilewati. ErrNotFound = tidak ada.
func (s *Store) DueFollowUp(ctx context.Context, filter FollowFilter, accs []Account, gaps []int, maxAge int, now time.Time, skip []int64) (*Lead, int, error) {
	cond, err := filter.cond()
	if err != nil {
		return nil, 0, err
	}
	if len(accs) == 0 {
		return nil, 0, ErrNotFound
	}
	held := strings.TrimPrefix(strings.Repeat(` OR (wa_server = ? AND wa_session = ?)`, len(accs)), " OR ")
	for i, g := range gaps {
		q := `SELECT ` + leadCols + ` FROM leads WHERE ` + cond + ` AND ` + followable + ` AND ` + followStep + ` = ?
			AND last_outbound_at <= ? AND last_outbound_at >= ?
			AND NOT EXISTS (SELECT 1 FROM followups f WHERE f.lead_id = leads.id
				AND (f.anchor = leads.last_outbound_at OR f.status IN ('review','approved','sending')))
			AND (` + held + `)`
		args := []any{Day(now), i, now.AddDate(0, 0, -g).Unix(), now.AddDate(0, 0, -maxAge).Unix()}
		for _, a := range accs {
			args = append(args, a.Server, a.Session)
		}
		for _, id := range skip {
			q += ` AND id != ?`
			args = append(args, id)
		}
		l, err := scanLead(s.db.QueryRowContext(ctx, q+` ORDER BY last_outbound_at, id LIMIT 1`, args...))
		if errors.Is(err, ErrNotFound) {
			continue
		}
		return l, i + 1, err
	}
	return nil, 0, ErrNotFound
}

// FollowChanged: status, jadwal, atau hasil cek nomornya tidak lagi memenuhi syarat.
const FollowChanged = "Status atau jadwal leads berubah."

// FollowUpBlocked: alasan draft tidak lagi layak dikirim, "" = masih layak.
// maxAge = batas umur pesan terakhir kita dalam hari, sama dengan DueFollowUp.
func (s *Store) FollowUpBlocked(ctx context.Context, f *FollowUp, filter FollowFilter, maxAge int, now time.Time) (string, error) {
	cond, err := filter.cond()
	if err != nil {
		return "", err
	}
	l, err := s.GetLead(ctx, f.LeadID)
	if err != nil {
		return "", err
	}
	stop, err := optedOut(ctx, s.db, l.Phone)
	if err != nil {
		return "", err
	}
	var ok bool
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM leads WHERE id = ? AND `+cond+` AND `+followable+`)`, l.ID, Day(now)).Scan(&ok)
	switch {
	case err != nil:
		return "", err
	case stop:
		return "Kontak membalas STOP.", nil
	case l.LastInboundAt >= l.LastOutboundAt:
		return "Kontak sudah membalas.", nil
	case l.LastOutboundAt != f.Anchor:
		return "Sudah ada pesan lain dari kita setelah draft ditulis.", nil
	case l.LastOutboundAt < now.AddDate(0, 0, -maxAge).Unix():
		return fmt.Sprintf("Kedaluwarsa: pesan terakhir kita sudah lebih dari %d hari.", maxAge), nil
	case !ok:
		return FollowChanged, nil
	}
	return "", nil
}

func (s *Store) InsertFollowUp(ctx context.Context, f FollowUp, at time.Time) (int64, error) {
	r, err := s.db.ExecContext(ctx, `INSERT INTO followups (lead_id, anchor, step, body, status, reason, provider, model, persona, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, f.LeadID, f.Anchor, f.Step, f.Body, f.Status, f.Reason, f.Provider, f.Model, f.Persona, at.Unix(), at.Unix())
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

const followCols = `f.id, f.lead_id, f.anchor, f.step, f.body, f.status, f.reason, f.provider, f.model, f.persona, f.created_at, f.updated_at,
	l.name, l.phone, l.category, l.wa_server, l.wa_session`

func scanFollow(r interface{ Scan(...any) error }) (*FollowUp, error) {
	var f FollowUp
	err := r.Scan(&f.ID, &f.LeadID, &f.Anchor, &f.Step, &f.Body, &f.Status, &f.Reason, &f.Provider, &f.Model, &f.Persona, &f.CreatedAt, &f.UpdatedAt,
		&f.Name, &f.Phone, &f.Label, &f.Server, &f.Session)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &f, err
}

func (s *Store) GetFollowUp(ctx context.Context, id int64) (*FollowUp, error) {
	return scanFollow(s.db.QueryRowContext(ctx, `SELECT `+followCols+` FROM followups f JOIN leads l ON l.id = f.lead_id WHERE f.id = ?`, id))
}

// ListFollowUps: draft yang masih berjalan (open=true; yang sudah disetujui dulu, lalu paling lama) atau
// yang sudah selesai (terbaru dulu).
func (s *Store) ListFollowUps(ctx context.Context, open bool, limit int) ([]FollowUp, error) {
	cond, order := `f.status IN ('review','approved','sending')`, `f.status = 'review', f.id`
	if !open {
		cond, order = `f.status IN ('sent','discarded','uncertain')`, `f.updated_at DESC, f.id DESC`
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+followCols+` FROM followups f JOIN leads l ON l.id = f.lead_id WHERE `+cond+` ORDER BY `+order+` LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FollowUp{}
	for rows.Next() {
		f, err := scanFollow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, rows.Err()
}

// MoveFollowUp mengubah status draft hanya kalau statusnya sekarang salah satu
// dari from, supaya dua tindakan bersamaan tidak saling menimpa. body kosong =
// isi tetap.
func (s *Store) MoveFollowUp(ctx context.Context, id int64, from []string, to, reason, body string, at time.Time) (bool, error) {
	args := []any{to, reason, body, body, at.Unix(), id}
	for _, f := range from {
		args = append(args, f)
	}
	return s.changed(ctx, `UPDATE followups SET status = ?, reason = ?, body = CASE WHEN ? = '' THEN body ELSE ? END, updated_at = ?
		WHERE id = ? AND status IN (`+strings.TrimSuffix(strings.Repeat("?,", len(from)), ",")+`)`, args...)
}

// ApproveFollowUp mencatat persetujuan admin, juga untuk draft yang tadinya
// disetujui otomatis. body kosong = isi tetap.
func (s *Store) ApproveFollowUp(ctx context.Context, id int64, body string, at time.Time) (bool, error) {
	return s.changed(ctx, `UPDATE followups SET status = 'approved', manual = 1, reason = '',
		body = CASE WHEN ? = '' THEN body ELSE ? END, updated_at = ?
		WHERE id = ? AND status IN ('review','approved')`, body, body, at.Unix(), id)
}

// ClaimFollowUp menandai draft sedang dikirim. false = tidak boleh dikirim:
// sudah diambil, dibuang, fiturnya baru dimatikan, atau disetujui otomatis
// padahal modenya Tinjau dulu.
func (s *Store) ClaimFollowUp(ctx context.Context, id int64, at time.Time) (bool, error) {
	return s.changed(ctx, `UPDATE followups SET status = 'sending', reason = '', updated_at = ?
		WHERE id = ? AND status = 'approved' AND `+followOn+` AND (manual = 1 OR `+followAuto+`)`, at.Unix(), id)
}

// HoldFollowUps mengembalikan draft yang disetujui otomatis ke peninjauan kalau
// modenya Tinjau dulu. Di mode Kirim otomatis tidak mengubah apa pun.
func (s *Store) HoldFollowUps(ctx context.Context, at time.Time) error {
	_, err := s.changed(ctx, `UPDATE followups SET status = 'review', reason = ?, updated_at = ?
		WHERE status = 'approved' AND manual = 0 AND NOT (`+followAuto+`)`,
		"Mode sekarang Tinjau dulu, dan draft ini belum tercatat disetujui admin.", at.Unix())
	return err
}

// changed menjalankan UPDATE dan melaporkan apakah ada baris yang berubah.
func (s *Store) changed(ctx context.Context, q string, args ...any) (bool, error) {
	r, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n > 0, err
}

// CountFollowUpsSince: draft yang ditulis sejak waktu itu (untuk batas harian).
func (s *Store) CountFollowUpsSince(ctx context.Context, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM followups WHERE created_at >= ?`, since.Unix()).Scan(&n)
	return n, err
}

// MarkFollowUpSent mencatat kiriman di draft dan di leads-nya.
func (s *Store) MarkFollowUpSent(ctx context.Context, f *FollowUp, at time.Time) error {
	if _, err := s.MoveFollowUp(ctx, f.ID, []string{FollowSending}, FollowSent, "", "", at); err != nil {
		return err
	}
	line := Day(at) + ": Follow up otomatis dari " + f.Session + "."
	_, err := s.db.ExecContext(ctx, `UPDATE leads SET last_outbound_at = MAX(last_outbound_at, ?),
		notes = CASE WHEN notes = '' THEN ? ELSE notes || char(10) || ? END, updated_at = ? WHERE id = ?`,
		at.Unix(), line, line, at.Unix(), f.LeadID)
	return err
}
