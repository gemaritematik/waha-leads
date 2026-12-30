// Siapa yang memegang percakapan: AI (auto balas) atau CS. Dipakai di daftar
// chat, kepala ruang chat, tabel leads, dan panel leads.

import { Bot, Headset } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { api, errorText, type Handler, type HandlerRef } from "@/lib/api";
import { useGuard } from "@/lib/session";
import { cn, formatDateTime } from "@/lib/utils";

const EVERY = 15_000;
/** Dikirim setelah pemegang berubah; semua tampilan ikut diperbarui. */
export const HANDLER_CHANGED = "handler-changed";

const refKey = (r: HandlerRef) => `${r.server}/${r.session}/${r.lead_id}`;

/** Pemegang tiap leads, diperbarui berkala. Yang belum dimuat = undefined. */
export function useHandlers(refs: HandlerRef[]) {
  const guard = useGuard();
  const [map, setMap] = useState<Record<string, Handler>>({});
  const key = refs.map(refKey).sort().join("|");
  const cur = useRef(refs);
  cur.current = refs;

  useEffect(() => {
    if (!key) return;
    let alive = true;
    const load = () => {
      guard(api.Handlers(cur.current))
        .then((r) => alive && setMap(Object.fromEntries(r.handlers.map((h) => [refKey(h), h]))))
        .catch(() => {}); // tampilan lama tetap; dicoba lagi berkala
    };
    load();
    const t = setInterval(() => !document.hidden && load(), EVERY);
    window.addEventListener(HANDLER_CHANGED, load);
    return () => {
      alive = false;
      clearInterval(t);
      window.removeEventListener(HANDLER_CHANGED, load);
    };
  }, [guard, key]);

  return useCallback((r: HandlerRef): Handler | undefined => map[refKey(r)], [map]);
}

export function useAssign() {
  const guard = useGuard();
  return useCallback(
    async (refs: HandlerRef[], to: "ai" | "cs") => {
      const r = await guard(api.AssignHandler(refs, to));
      window.dispatchEvent(new Event(HANDLER_CHANGED));
      return r;
    },
    [guard],
  );
}

/** Penjelasan keadaannya dalam satu kalimat. */
export function handlerInfo(h: Handler): string {
  if (h.handler === "ai") {
    return (h.auto ? "AI membalas pesan berikutnya secara otomatis." : "AI menulis balasan, lalu ditinjau dulu sebelum dikirim.") + (h.needs_human ? " Pesan terakhirnya perlu dijawab CS." : "");
  }
  if (!h.can_assign) return `AI tidak membalas kontak ini. ${h.reason ?? ""}`.trim();
  const until = h.until > 0 ? ` Kembali ke AI ${formatDateTime(h.until)}.` : h.until < 0 ? " Sampai diserahkan lagi ke AI." : "";
  return `CS yang membalas. ${h.reason ?? ""}${until}`;
}

export function HandlerBadge({ handler: h, className }: { handler?: Handler; className?: string }) {
  if (!h) return null;
  const ai = h.handler === "ai";
  const Icon = ai ? Bot : Headset;
  return (
    <span
      title={handlerInfo(h)}
      className={cn(
        "inline-flex shrink-0 items-center gap-1 rounded-[4px] px-1.5 text-xs whitespace-nowrap",
        h.needs_human ? "bg-warn-soft text-warn" : ai ? "bg-accent-soft font-medium text-accent" : "bg-paper text-ink-2",
        className,
      )}
    >
      <Icon className="size-3" aria-hidden />
      {h.needs_human ? "Perlu CS" : ai ? "AI" : "CS"}
    </span>
  );
}

/** Tombol pilihan AI / CS untuk satu leads. */
export function HandlerSwitch({ target, info = false, inline = false }: { target: HandlerRef; info?: boolean; /** Keterangan di samping, satu baris. */ inline?: boolean }) {
  const h = useHandlers([target])(target);
  const assign = useAssign();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  if (!h) return null;

  async function pick(to: "ai" | "cs") {
    if (h?.handler === to) return;
    setBusy(true);
    setError("");
    try {
      await assign([target], to);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }

  const option = (to: "ai" | "cs", label: string, Icon: typeof Bot) => {
    const on = h.handler === to;
    return (
      <button
        type="button"
        role="radio"
        aria-checked={on}
        disabled={busy || (!h.can_assign && !on)}
        onClick={() => void pick(to)}
        className={cn(
          "inline-flex items-center gap-1 rounded-[5px] px-2 py-0.5 text-sm whitespace-nowrap disabled:cursor-not-allowed disabled:opacity-45",
          on ? (to === "ai" ? "bg-accent-soft font-medium text-accent" : "bg-surface font-medium text-ink shadow-sm") : "text-ink-3 hover:text-ink",
        )}
      >
        <Icon className="size-3.5" aria-hidden />
        {label}
      </button>
    );
  };

  return (
    <div className={inline ? "flex min-w-0 items-center gap-2.5" : ""}>
      <div role="radiogroup" aria-label="Dipegang" title={error || handlerInfo(h)} className={cn("inline-flex shrink-0 gap-0.5 rounded-[7px] border bg-paper p-0.5", error ? "border-danger" : "border-line")}>
        {option("ai", "AI", Bot)}
        {option("cs", "CS", Headset)}
      </div>
      {info && <p title={error || handlerInfo(h)} className={cn("text-sm", inline ? "min-w-0 truncate" : "mt-1", error ? "text-danger" : "text-ink-3")}>{error || handlerInfo(h)}</p>}
    </div>
  );
}
