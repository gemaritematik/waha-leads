import { useCallback, useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent } from "@/components/ui/dialog";
import { Input, Label, NativeSelect, Textarea } from "@/components/ui/input";
import { api, UNREACHABLE, type AIProvider, type FollowScope, type FollowUpConfig, type FollowUpDraft, type FollowUpStatus, type Persona } from "@/lib/api";
import { chatHash } from "@/lib/chatlink";
import { useGuard } from "@/lib/session";
import { cn, formatPhone, relativeTime } from "@/lib/utils";

const RESULT: Record<string, [string, string]> = {
  sent: ["Terkirim", "text-accent"],
  discarded: ["Dibuang", "text-ink-3"],
  uncertain: ["Tidak pasti", "text-warn"],
};
const parseDays = (s: string) => s.split(/[\s,]+/).filter(Boolean).map(Number);

/** Auto follow up: aturan, draft yang menunggu ditinjau, dan hasilnya. */
export function AutoFollowUpPage({ onGo }: { onGo: (page: "ai" | "personas") => void }) {
  const guard = useGuard();
  const [st, setSt] = useState<FollowUpStatus | null>(null);
  const [cfg, setCfg] = useState<FollowUpConfig | null>(null);
  const [days, setDays] = useState("");
  const [personas, setPersonas] = useState<Persona[] | null>(null);
  const [providers, setProviders] = useState<AIProvider[] | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [confirmOn, setConfirmOn] = useState(false);
  const [editing, setEditing] = useState<{ draft: FollowUpDraft; body: string } | null>(null);

  const apply = useCallback((s: FollowUpStatus) => {
    setSt(s);
    setCfg(structuredClone(s.config));
    setDays(s.config.days.join(", "));
  }, []);
  const refresh = useCallback(() => guard(api.FollowUpStatus()).then(setSt), [guard]);
  const loadProviders = useCallback(() => guard(api.AIProviders()).then((r) => setProviders(r.providers ?? [])), [guard]);

  useEffect(() => {
    const fail = (e: unknown) => setError(String(e));
    guard(api.FollowUpStatus()).then(apply).catch(fail);
    guard(api.Personas()).then((p) => setPersonas(p ?? [])).catch(fail);
    loadProviders().catch(fail);
    const t = setInterval(() => refresh().catch(() => {}), 30_000);
    return () => clearInterval(t);
  }, [guard, apply, refresh, loadProviders]);

  async function run(action: () => Promise<unknown>) {
    setBusy(true);
    setError("");
    try {
      await action();
    } catch (e) {
      setError(String(e).replace(UNREACHABLE, ""));
    } finally {
      setBusy(false);
    }
  }
  const save = (next: FollowUpConfig) => run(async () => apply(await guard(api.SetFollowUp({ ...next, days: parseDays(days) }))));
  const act = (action: () => Promise<void>) =>
    run(async () => {
      try {
        await guard(action());
      } finally {
        await refresh();
      }
    });

  if (!cfg || !st || !personas || !providers) return <div className="p-4 text-ink-3">{error || "Memuat…"}</div>;
  const dirty = JSON.stringify({ ...cfg, days: parseDays(days) }) !== JSON.stringify(st.config);
  const main = providers.find((p) => p.main);
  const missing = !main ? "ai" : personas.length === 0 ? "personas" : null;
  const review = st.drafts.filter((d) => d.status === "review");
  const queued = st.drafts.filter((d) => d.status !== "review");
  const set = (patch: Partial<FollowUpConfig>) => setCfg({ ...cfg, ...patch });

  return (
    <div className="flex h-full min-w-0 flex-col">
      <header className="flex items-center gap-3 border-b border-line px-4 pt-4 pb-3">
        <h1 className="text-xl font-semibold">Auto follow up</h1>
        <span className={st.active ? "font-medium text-accent" : "text-ink-3"}>{st.config.enabled ? (st.active ? "● Berjalan" : "Menyala, di luar jam aktif") : "Mati"}</span>
        <span className="text-ink-3">
          · {st.draft_today} dari {st.config.daily_limit} draft hari ini
        </span>
        <Button
          className="ml-auto"
          variant={st.config.enabled ? "danger-outline" : "primary"}
          disabled={busy || (!st.config.enabled && (!!missing || !cfg.persona_id))}
          onClick={() => (st.config.enabled ? save({ ...st.config, enabled: false }) : setConfirmOn(true))}
        >
          {st.config.enabled ? "Matikan" : "Nyalakan"}
        </Button>
      </header>
      {error && <div className="border-b border-line bg-danger-soft px-4 py-2 text-danger">{error}</div>}
      {st.config.enabled && st.error && <div className="border-b border-line bg-warn-soft px-4 py-2 text-warn">Draft tertahan: {st.error}</div>}
      <div className="min-h-0 flex-1 overflow-y-auto p-4">
        <div className="max-w-[1100px] space-y-4">
          {missing && (
            <div className="flex items-center gap-3 rounded-[7px] border border-line bg-paper p-4">
              <p className="flex-1">{missing === "ai" ? "Tambahkan dulu penyedia AI yang akan menulis draft." : "Buat dulu persona: cara AI berbicara ke leads."}</p>
              <Button variant="primary" onClick={() => onGo(missing)}>
                {missing === "ai" ? "Buka Penyedia AI" : "Buka Persona"}
              </Button>
            </div>
          )}
          <section className="rounded-[7px] border border-line p-4">
            <h2 className="mb-3 font-semibold">Aturan</h2>
            <div className="grid grid-cols-[repeat(auto-fit,minmax(200px,1fr))] gap-3">
              <div>
                <Label htmlFor="fu-persona">Persona</Label>
                <NativeSelect id="fu-persona" className="w-full" value={cfg.persona_id} onChange={(e) => set({ persona_id: Number(e.target.value) })}>
                  <option value={0}>Pilih persona…</option>
                  {personas.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </NativeSelect>
              </div>
              <div>
                <Label htmlFor="fu-ai">Penyedia AI</Label>
                <NativeSelect
                  id="fu-ai"
                  className="w-full"
                  disabled={busy || !main}
                  value={main?.id ?? 0}
                  onChange={(e) => {
                    const id = Number(e.target.value);
                    run(async () => {
                      await guard(api.SetMainAI(id));
                      await loadProviders();
                    });
                  }}
                >
                  {!main && <option value={0}>Belum ada</option>}
                  {providers.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </NativeSelect>
                {main && <p className="mt-1 text-sm break-words text-ink-3">Model: {main.model}</p>}
              </div>
              <div>
                <Label htmlFor="fu-mode">Mode</Label>
                <NativeSelect id="fu-mode" className="w-full" value={cfg.auto ? "auto" : "review"} onChange={(e) => set({ auto: e.target.value === "auto" })}>
                  <option value="review">Tinjau dulu</option>
                  <option value="auto">Kirim otomatis</option>
                </NativeSelect>
                {cfg.auto && <p className="mt-1 text-sm text-warn">Hanya draft dengan angka atau link di luar daftar fakta yang tetap ditinjau.</p>}
                {st.config.auto && !cfg.auto && <p className="mt-1 text-sm text-ink-3">Draft yang disetujui otomatis dan belum terkirim akan menunggu ditinjau.</p>}
              </div>
              <div>
                <Label htmlFor="fu-scope">Leads yang di-follow up</Label>
                <NativeSelect id="fu-scope" className="w-full" value={cfg.scope} onChange={(e) => set({ scope: e.target.value as FollowScope })}>
                  <option value="semua">Belum balas + Minat</option>
                  <option value="belum_balas">Belum balas saja</option>
                  <option value="minat">Minat saja</option>
                </NativeSelect>
                <label className="mt-1.5 flex items-start gap-1.5 text-sm text-ink-2">
                  <input type="checkbox" className="mt-0.5 accent-accent" checked={cfg.include_inbound} onChange={(e) => set({ include_inbound: e.target.checked })} />
                  Ikutkan orang yang chat duluan
                </label>
                {cfg.include_inbound && <p className="mt-0.5 text-sm text-warn">Chat pribadi di nomor yang sama bisa ikut dibaca AI.</p>}
              </div>
              <div>
                <Label htmlFor="fu-days">Hari follow up</Label>
                <Input id="fu-days" value={days} placeholder="2, 4, 7" onChange={(e) => setDays(e.target.value)} />
                <p className="mt-1 text-sm text-ink-3">Dihitung dari pesan terakhir kita. {parseDays(days).length} kali, lalu berhenti.</p>
              </div>
              <div className="grid grid-cols-2 gap-2">
                <div>
                  <Label htmlFor="fu-start">Mulai (jam)</Label>
                  <Input id="fu-start" type="number" min={0} max={23} value={cfg.start_hour} onChange={(e) => set({ start_hour: Number(e.target.value) })} />
                </div>
                <div>
                  <Label htmlFor="fu-end">Selesai (jam)</Label>
                  <Input id="fu-end" type="number" min={1} max={24} value={cfg.end_hour} onChange={(e) => set({ end_hour: Number(e.target.value) })} />
                </div>
              </div>
              <div>
                <Label htmlFor="fu-limit">Batas draft per hari</Label>
                <Input id="fu-limit" type="number" min={1} max={1000} value={cfg.daily_limit} onChange={(e) => set({ daily_limit: Number(e.target.value) })} />
              </div>
            </div>
            <p className="mt-3 max-w-[760px] text-sm text-ink-3">
              Berhenti kalau kontak membalas atau mengirim STOP. Tidak ikut: leads di nomor tanpa webhook, obrolan yang lebih lama dari 30 hari, dan leads yang jadwal follow
              up-nya diisi manual ke tanggal mendatang. Jeda antarpesan per nomor dihitung bersama Auto kirim.
            </p>
            {dirty && (
              <div className="mt-3 flex gap-2">
                <Button variant="primary" disabled={busy} onClick={() => save(cfg)}>
                  Simpan aturan
                </Button>
                <Button disabled={busy} onClick={() => apply(st)}>
                  Batal
                </Button>
              </div>
            )}
          </section>

          <section className="rounded-[7px] border border-line p-4">
            <h2 className="font-semibold">Menunggu ditinjau ({review.length})</h2>
            {review.length === 0 && <p className="mt-1 text-ink-3">Tidak ada draft yang menunggu.</p>}
            {review.map((d) => (
              <DraftRow key={d.id} d={d}>
                <Button size="sm" variant="primary" disabled={busy} onClick={() => act(() => api.ApproveFollowUp(d.id, ""))}>
                  Setujui
                </Button>
                <Button size="sm" disabled={busy} onClick={() => setEditing({ draft: d, body: d.body })}>
                  Ubah
                </Button>
                <Button size="sm" variant="ghost" disabled={busy} onClick={() => act(() => api.DiscardFollowUp(d.id))}>
                  Buang
                </Button>
              </DraftRow>
            ))}
          </section>

          {queued.length > 0 && (
            <section className="rounded-[7px] border border-line p-4">
              <h2 className="font-semibold">Menunggu giliran kirim ({queued.length})</h2>
              <p className="text-sm text-ink-3">
                {st.config.enabled ? "Dikirim satu per satu sesuai jeda nomornya, di jam aktif." : "Belum dikirim karena auto follow up mati."}
              </p>
              {queued.map((d) => (
                <DraftRow key={d.id} d={d}>
                  {d.status === "sending" ? (
                    <span className="text-ink-3">Sedang dikirim…</span>
                  ) : (
                    <Button size="sm" variant="ghost" disabled={busy} onClick={() => act(() => api.DiscardFollowUp(d.id))}>
                      Batalkan
                    </Button>
                  )}
                </DraftRow>
              ))}
            </section>
          )}

          {st.recent.length > 0 && (
            <section className="rounded-[7px] border border-line p-4">
              <h2 className="font-semibold">Hasil terakhir</h2>
              {st.recent.map((d) => (
                <DraftRow key={d.id} d={d}>
                  <span className={cn("font-medium", RESULT[d.status]?.[1])}>{RESULT[d.status]?.[0]}</span>
                  <span className="text-sm text-ink-3">{relativeTime(d.updated_at)}</span>
                </DraftRow>
              ))}
            </section>
          )}
        </div>
      </div>

      <Dialog open={!!editing} onOpenChange={(o) => !o && setEditing(null)}>
        {editing && (
          <DialogContent className="w-[520px]" title={`Ubah pesan untuk ${editing.draft.name || formatPhone(editing.draft.phone)}`}>
            <Textarea aria-label="Isi pesan" autoFocus rows={7} maxLength={4000} value={editing.body} onChange={(e) => setEditing({ ...editing, body: e.target.value })} />
            <div className="mt-3 flex justify-end gap-2">
              <DialogClose asChild>
                <Button>Batal</Button>
              </DialogClose>
              <Button
                variant="primary"
                disabled={!editing.body.trim()}
                onClick={() => {
                  const { draft, body } = editing;
                  setEditing(null);
                  act(() => api.ApproveFollowUp(draft.id, body.trim()));
                }}
              >
                Simpan dan setujui
              </Button>
            </div>
          </DialogContent>
        )}
      </Dialog>
      <Dialog open={confirmOn} onOpenChange={setConfirmOn}>
        <DialogContent
          title="Nyalakan auto follow up?"
          description={
            cfg.auto
              ? "Mode kirim otomatis: AI menulis dan mengirim pesan ke leads tanpa ditinjau. Pesan terakhir di chat dikirim ke penyedia AI."
              : "AI mulai menulis draft untuk leads yang waktunya tiba. Tidak ada yang terkirim sebelum disetujui. Pesan terakhir di chat dikirim ke penyedia AI."
          }
        >
          <div className="flex justify-end gap-2">
            <DialogClose asChild>
              <Button>Batal</Button>
            </DialogClose>
            <Button
              variant="primary"
              onClick={() => {
                setConfirmOn(false);
                save({ ...cfg, enabled: true });
              }}
            >
              Nyalakan
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function DraftRow({ d, children }: { d: FollowUpDraft; children: React.ReactNode }) {
  return (
    <div className="flex items-start gap-4 border-t border-line/70 py-2.5 first-of-type:mt-2">
      <div className="w-[170px] shrink-0">
        <a className="font-medium hover:underline" href={chatHash(d.lead_id)}>
          {d.name || formatPhone(d.phone)}
        </a>
        <div className="text-sm text-ink-3">
          {[d.label, `ke-${d.step}`, d.session].filter(Boolean).join(" · ")}
        </div>
      </div>
      <div className="min-w-0 flex-1">
        <p className="selectable break-words whitespace-pre-wrap">{d.body}</p>
        {d.reason && <p className={cn("mt-0.5 text-sm", d.status === "review" ? "text-warn" : "text-ink-3")}>{d.status === "review" ? `Perlu dicek: ${d.reason}` : d.reason}</p>}
      </div>
      <div className="flex shrink-0 items-center gap-1">{children}</div>
    </div>
  );
}
