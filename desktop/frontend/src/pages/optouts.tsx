import { useCallback, useEffect, useState } from "react";
import { OptOutActions } from "@/components/optout-actions";
import { api, errorText, type OptOut } from "@/lib/api";
import { chatHash } from "@/lib/chatlink";
import { useGuard } from "@/lib/session";
import { formatDateTime, formatPhone } from "@/lib/utils";

/** Kontak yang minta berhenti, dan yang masih perlu diputuskan. */
export function OptOutsPage({ onCount }: { onCount: (n: number) => void }) {
  const guard = useGuard();
  const [list, setList] = useState<OptOut[] | null>(null);
  const [error, setError] = useState("");

  const load = useCallback(
    () =>
      guard(api.OptOuts())
        .then((r) => {
          setList(r.entries);
          onCount(r.entries.filter((e) => e.review).length);
          setError("");
        })
        .catch((e) => setError(errorText(e))),
    [guard, onCount],
  );
  useEffect(() => {
    void load();
  }, [load]);

  const section = (title: string, note: string, rows: OptOut[], empty: string) => (
    <section>
      <h2 className="font-semibold">
        {title} ({rows.length})
      </h2>
      <p className="mt-0.5 mb-2 text-sm text-ink-3">{note}</p>
      {rows.length === 0 ? (
        <p className="text-ink-3">{empty}</p>
      ) : (
        <ul className="divide-y divide-line/70 border-y border-line/70">
          {rows.map((e) => (
            <li key={e.phone} className="flex flex-wrap items-center gap-x-4 gap-y-2 py-2.5">
              <div className="min-w-[220px] flex-1">
                <div>
                  <span className="font-medium">{e.name || formatPhone(e.phone)}</span>
                  <span className="ml-2 text-sm text-ink-3">
                    {e.name && `${formatPhone(e.phone)} · `}
                    {formatDateTime(e.at)}
                  </span>
                </div>
                <p className="selectable mt-0.5 text-ink-2">{e.body ? `“${e.body}”` : <span className="text-ink-3">Pesannya tidak tercatat.</span>}</p>
              </div>
              {!!e.lead_id && (
                <a className="text-ink-2 underline decoration-line-strong underline-offset-2 hover:text-ink" href={chatHash(e.lead_id)}>
                  Buka chat
                </a>
              )}
              <OptOutActions entry={e} onDone={() => void load()} />
            </li>
          ))}
        </ul>
      )}
    </section>
  );

  return (
    <div className="flex h-full min-w-0 flex-col">
      <header className="border-b border-line px-4 pt-4 pb-3">
        <h1 className="text-xl font-semibold">Kontak STOP</h1>
        <p className="mt-1 text-sm text-ink-3">Kontak di halaman ini tidak dikirimi auto kirim, auto follow up, atau auto balas. CS tetap bisa membalas lewat Chat.</p>
      </header>
      {error && <div className="border-b border-line bg-danger-soft px-4 py-2 text-danger">{error}</div>}
      <div className="min-h-0 flex-1 space-y-8 overflow-y-auto p-4">
        {!list ? (
          <p className="text-ink-3">{error ? "" : "Memuat…"}</p>
        ) : (
          <>
            {section(
              "Perlu diputuskan",
              "Pesannya mirip minta berhenti, tapi belum pasti. Kiriman otomatis ditahan sampai Anda memilih.",
              list.filter((e) => e.review),
              "Tidak ada yang perlu diputuskan.",
            )}
            {section(
              "Sudah berhenti",
              "Kalau dibatalkan, kontaknya boleh dihubungi lagi sampai ia minta berhenti lagi.",
              list.filter((e) => !e.review),
              "Belum ada kontak yang minta berhenti.",
            )}
          </>
        )}
      </div>
    </div>
  );
}
