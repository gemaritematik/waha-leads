import { useCallback, useEffect, useState } from "react";
import { INTENTS, LeadInsightView, ScoreBadge } from "@/components/lead-insight";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input, Label, NativeSelect } from "@/components/ui/input";
import { api, errorText, type InsightConfig, type InsightStatus, type LeadInsight } from "@/lib/api";
import { chatHash } from "@/lib/chatlink";
import { useGuard } from "@/lib/session";
import { formatPhone } from "@/lib/utils";

/** Intelijen leads: siapa yang perlu dihubungi lebih dulu, dan kenapa. */
export function InsightsPage() {
  const guard = useGuard();
  const [st, setSt] = useState<InsightStatus | null>(null);
  const [cfg, setCfg] = useState<InsightConfig | null>(null);
  const [filter, setFilter] = useState("");
  const [open, setOpen] = useState<LeadInsight | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const refresh = useCallback(() => guard(api.InsightStatus()).then(setSt), [guard]);
  useEffect(() => {
    guard(api.InsightStatus())
      .then((s) => {
        setSt(s);
        setCfg(s.config);
      })
      .catch((e) => setError(errorText(e)));
    const t = setInterval(() => refresh().catch(() => {}), 30_000);
    return () => clearInterval(t);
  }, [guard, refresh]);

  async function save(next: InsightConfig) {
    setBusy(true);
    setError("");
    try {
      const s = await guard(api.SetInsightConfig(next));
      setSt(s);
      setCfg(s.config);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }

  if (!st || !cfg) return <div className="p-4 text-ink-3">{error || "Memuat…"}</div>;
  const dirty = JSON.stringify(cfg) !== JSON.stringify(st.config);
  const shown = st.leads.filter((l) => !filter || (filter === "human" ? l.needs_human : l.insight?.intent === filter));
  const human = st.leads.filter((l) => l.needs_human).length;

  return (
    <div className="flex h-full min-w-0 flex-col">
      <header className="flex items-center gap-3 border-b border-line px-4 pt-4 pb-3">
        <h1 className="text-xl font-semibold">Intelijen leads</h1>
        <span className={st.config.enabled ? "font-medium text-accent" : "text-ink-3"}>{st.config.enabled ? "● Analisis menyala" : "Analisis mati"}</span>
        <span className="text-ink-3">
          · {st.analyzed_today} dari {st.config.daily_limit} analisis hari ini
        </span>
        <Button className="ml-auto" variant={st.config.enabled ? "danger-outline" : "primary"} disabled={busy} onClick={() => save({ ...cfg, enabled: !st.config.enabled })}>
          {st.config.enabled ? "Matikan" : "Nyalakan"}
        </Button>
      </header>
      {error && <div className="border-b border-line bg-danger-soft px-4 py-2 text-danger">{error}</div>}
      {st.config.enabled && st.error && <div className="border-b border-line bg-warn-soft px-4 py-2 text-warn">Analisis tertahan: {st.error}</div>}
      <div className="flex flex-wrap items-end gap-4 border-b border-line px-4 py-3">
        <div>
          <Label htmlFor="in-filter">Tampilkan</Label>
          <NativeSelect id="in-filter" value={filter} onChange={(e) => setFilter(e.target.value)}>
            <option value="">Semua ({st.total})</option>
            <option value="human">Perlu ditangani ({human})</option>
            {Object.entries(INTENTS).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </NativeSelect>
        </div>
        <div className="w-32">
          <Label htmlFor="in-limit">Batas per hari</Label>
          <Input id="in-limit" type="number" min={1} max={5000} value={cfg.daily_limit} onChange={(e) => setCfg({ ...cfg, daily_limit: Number(e.target.value) })} />
        </div>
        <label className="flex items-center gap-1.5 pb-1.5">
          <input type="checkbox" className="accent-accent" checked={cfg.include_inbound} onChange={(e) => setCfg({ ...cfg, include_inbound: e.target.checked })} />
          Ikutkan orang yang chat duluan
        </label>
        {dirty && (
          <Button variant="primary" disabled={busy} onClick={() => save(cfg)}>
            Simpan
          </Button>
        )}
        <p className="basis-full text-sm text-ink-3">
          Saat menyala, balasan baru dari leads dikirim ke penyedia AI utama untuk dibaca maksudnya. Tidak ada pesan yang dikirim dan status leads
          tidak diubah. {cfg.include_inbound ? "Chat pribadi di nomor yang sama bisa ikut dibaca." : "Orang yang chat duluan dilewati karena bisa jadi chat pribadi."}
        </p>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto">
        {shown.length === 0 ? (
          <p className="p-4 text-ink-3">
            {st.total === 0 ? "Belum ada leads yang dianalisis. Nyalakan analisis, atau analisis satu leads dari panelnya di halaman Leads." : "Tidak ada yang cocok."}
          </p>
        ) : (
          <table className="w-full border-collapse text-left">
            <thead className="sticky top-0 bg-paper text-sm text-ink-3">
              <tr className="border-b border-line">
                <th className="w-16 px-4 py-1.5 font-medium">Skor</th>
                <th className="w-48 px-2 py-1.5 font-medium">Leads</th>
                <th className="w-36 px-2 py-1.5 font-medium">Intent</th>
                <th className="px-2 py-1.5 font-medium">Saran</th>
                <th className="w-44 px-4 py-1.5" />
              </tr>
            </thead>
            <tbody>
              {shown.map((l) => (
                <tr key={l.lead_id} className="border-b border-line/70">
                  <td className="px-4 py-2">
                    <ScoreBadge score={l.score} />
                  </td>
                  <td className="px-2 py-2">
                    <div className="font-medium">{l.name || formatPhone(l.phone)}</div>
                    <div className="text-sm text-ink-3">{[l.label, l.session].filter(Boolean).join(" · ")}</div>
                  </td>
                  <td className="px-2 py-2">
                    {INTENTS[l.insight?.intent ?? ""] ?? "-"}
                    {l.needs_human && <div className="text-sm font-medium text-warn">Perlu ditangani</div>}
                  </td>
                  <td className="px-2 py-2 text-ink-2">{l.insight?.next_action || l.insight?.summary}</td>
                  <td className="px-4 py-1.5">
                    <div className="flex items-center justify-end gap-2">
                      <Button size="sm" onClick={() => setOpen(l)}>
                        Alasan
                      </Button>
                      <a className="text-ink-2 underline decoration-line-strong underline-offset-2 hover:text-ink" href={chatHash(l.lead_id)}>
                        Buka chat
                      </a>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
      <Dialog open={!!open} onOpenChange={(o) => !o && setOpen(null)}>
        {open && (
          <DialogContent className="max-h-[88vh] w-[560px] overflow-y-auto" title={open.name || formatPhone(open.phone)}>
            <LeadInsightView id={open.lead_id} onChanged={() => void refresh()} />
          </DialogContent>
        )}
      </Dialog>
    </div>
  );
}
