package chatgpt

import "context"

// Module adalah connector yang siap dipasang.
//
// KERANGKA: isi diganti paket kerja 8; tanda tangan tetap.
type Module struct{ status Status }

// Setup menyiapkan connector. Tidak pernah gagal dan tidak panik: masalah
// dicatat ke log dan menghasilkan StatusUnavailable, supaya layanan host lain
// tetap jalan.
func Setup(ctx context.Context, o Options) *Module { return &Module{status: StatusDisabled} }

// Status melaporkan keadaan modul.
func (m *Module) Status() Status { return m.status }

// Mount memasang semua route ke mux. StatusDisabled tidak memasang apa pun.
func (m *Module) Mount(mux Mux) {}

// Run membersihkan data kedaluwarsa secara berkala sampai ctx selesai. Langsung
// kembali bila status bukan StatusReady.
func (m *Module) Run(ctx context.Context) {}
