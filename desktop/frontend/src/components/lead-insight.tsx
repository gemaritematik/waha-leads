// Skor beserta alasannya, intent, dan ingatan AI untuk satu leads.

import { useCallback, useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { Label, Textarea } from "@/components/ui/input";
import { api, errorText, type LeadInsight } from "@/lib/api";
import { useGuard } from "@/lib/session";
import { cn, relativeTime } from "@/lib/utils";

export const INTENTS: Record<string, string> = {
  siap_beli: "Siap beli",
  tanya_harga: "Tanya harga",
  tertarik: "Tertarik",
  pertanyaan_lain: "Bertanya",
  keberatan: "Keberatan",
  netral: "Netral",
  balasan_otomatis: "Balasan otomatis",
  penolakan: "Menolak",
  opt_out: "Minta berhenti",
};
const STAGES: Record<string, string> = { perkenalan: "Perkenalan", penjajakan: "Penjajakan", pertimbangan: "Pertimbangan", siap_beli: "Siap beli", selesai: "Selesai" };

export function ScoreBadge({ score }: { score: number }) {
  const tone = score >= 60 ? "bg-accent text-white" : score >= 30 ? "bg-warn-soft text-warn" : "bg-black/[0.05] text-ink-2";
  return <span className={cn("tabular inline-block w-9 rounded-[4px] py-0.5 text-center text-sm font-semibold", tone)}>{score}</span>;
}

export function LeadInsightView({ id, onChanged }: { id: number; onChanged?: () => void }) {
  const guard = useGuard();
  const [d, setD] = useState<LeadInsight | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [edit, setEdit] = useState<{ summary: string; facts: string } | null>(null);

  const load = useCallback(() => guard(api.LeadInsight(id)).then(setD), [guard, id]);
  useEffect(() => {
    load().catch((e) => setError(errorText(e)));
  }, [load]);

  async function run(what: string, job: () => Promise<unknown>) {
    setBusy(what);
    setError("");
    try {
      await job();
      onChanged?.();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy("");
    }
  }
  const saveMemory = () =>
    run("memory", async () => {
      if (!d?.insight || !edit) return;
      const kinds = new Map(d.insight.facts.map((f) => [f.text, f.kind]));
      const facts = edit.facts.split("\n").map((t) => t.trim()).filter(Boolean).map((text) => ({ kind: kinds.get(text) ?? "lain", text }));
      await guard(api.SaveMemory(id, edit.summary.trim(), facts));
      setEdit(null);
      await load();
    });

  if (!d) return <p className="text-ink-3">{error || "Memuat…"}</p>;
  const i = d.insight;
  return (
    <div className="space-y-4">
      {d.needs_human && (
        <div className="flex items-center gap-3 rounded-md bg-warn-soft px-3 py-2 text-warn">
          <span className="flex-1">Perlu ditangani orang. {i?.handover_reason}</span>
          <Button size="sm" disabled={!!busy} onClick={() => run("handover", async () => (await guard(api.ResolveHandover(id)), await load()))}>
            Sudah ditangani
          </Button>
        </div>
      )}
      {i?.intent ? (
        <div>
          <p>
            <span className="font-medium">{INTENTS[i.intent] ?? i.intent}</span>
            <span className="text-ink-3">
              {" "}
              · keyakinan {Math.round(i.confidence * 100)}% · {STAGES[i.stage] ?? i.stage}
              {i.updated_at > 0 && ` · ${relativeTime(i.updated_at)}`}
            </span>
          </p>
          {i.evidence && <p className="selectable mt-0.5 text-ink-2 italic">“{i.evidence}”</p>}
          {i.next_action && (
            <p className="mt-1">
              <span className="text-ink-3">Saran: </span>
              {i.next_action}
            </p>
          )}
        </div>
      ) : (
        <p className="text-ink-3">Belum dianalisis AI. Skor di bawah dihitung dari data yang ada.</p>
      )}
      <div>
        <div className="mb-1 flex items-center gap-2">
          <h3 className="font-semibold">Skor</h3>
          <ScoreBadge score={d.score} />
        </div>
        <ul className="divide-y divide-line/70 border-y border-line/70">
          {d.reasons.map((r) => (
            <li key={r.label} className="flex justify-between gap-3 py-1">
              <span>{r.label}</span>
              <span className={cn("tabular shrink-0 font-medium", r.points < 0 ? "text-danger" : "text-accent")}>
                {r.points > 0 ? "+" : ""}
                {r.points}
              </span>
            </li>
          ))}
          {d.reasons.length === 0 && <li className="py-1 text-ink-3">Belum ada sinyal.</li>}
        </ul>
      </div>
      {i && (
        <div>
          <div className="mb-1 flex items-center gap-2">
            <h3 className="font-semibold">Ingatan tentang kontak</h3>
            {!edit && (
              <Button size="sm" variant="ghost" onClick={() => setEdit({ summary: i.summary, facts: i.facts.map((f) => f.text).join("\n") })}>
                Ubah
              </Button>
            )}
          </div>
          {edit ? (
            <div className="space-y-2">
              <div>
                <Label htmlFor="mem-sum">Ringkasan</Label>
                <Textarea id="mem-sum" rows={3} maxLength={600} value={edit.summary} onChange={(e) => setEdit({ ...edit, summary: e.target.value })} />
              </div>
              <div>
                <Label htmlFor="mem-facts">Fakta, satu per baris (maks 15)</Label>
                <Textarea id="mem-facts" rows={4} value={edit.facts} onChange={(e) => setEdit({ ...edit, facts: e.target.value })} />
              </div>
              <div className="flex gap-2">
                <Button size="sm" variant="primary" disabled={!!busy} onClick={saveMemory}>
                  Simpan ingatan
                </Button>
                <Button size="sm" onClick={() => setEdit(null)}>
                  Batal
                </Button>
              </div>
            </div>
          ) : (
            <>
              <p className="selectable">{i.summary || <span className="text-ink-3">Belum ada.</span>}</p>
              {i.facts.length > 0 && (
                <ul className="selectable mt-1 list-disc pl-4 text-ink-2">
                  {i.facts.map((f) => (
                    <li key={f.text}>{f.text}</li>
                  ))}
                </ul>
              )}
            </>
          )}
        </div>
      )}
      {(d.history?.length ?? 0) > 1 && (
        <div>
          <h3 className="mb-1 font-semibold">Riwayat intent</h3>
          <ul className="text-sm text-ink-2">
            {d.history!.map((h, n) => (
              <li key={n}>
                {relativeTime(h.msg_ts)}: {INTENTS[h.intent] ?? h.intent} ({Math.round(h.confidence * 100)}%)
              </li>
            ))}
          </ul>
        </div>
      )}
      {error && <div className="rounded-md bg-danger-soft px-3 py-2 text-danger">{error}</div>}
      <Button disabled={!!busy} onClick={() => run("analyze", async () => setD(await guard(api.AnalyzeLead(id))))}>
        {busy === "analyze" ? "Menganalisis…" : i?.intent ? "Analisis ulang" : "Analisis sekarang"}
      </Button>
    </div>
  );
}
