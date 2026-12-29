// Jeda atau lanjutkan auto balas untuk kontak yang sedang dibuka. Tidak tampil
// kalau nomornya tidak memakai auto balas atau kontaknya memang tidak dibalas.

import { useCallback, useEffect, useState } from "react";
import { Bot, BotOff } from "lucide-react";
import { Button } from "@/components/ui/button";
import { api, errorText, type ChatReplyState } from "@/lib/api";
import { useGuard } from "@/lib/session";
import { formatDateTime } from "@/lib/utils";

const EVERY = 15_000;

export function AutoReplyToggle({ server, session, leadId }: { server: string; session: string; leadId: number }) {
  const guard = useGuard();
  const [st, setSt] = useState<ChatReplyState | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const load = useCallback(() => guard(api.ChatReplyState(server, session, leadId)).then(setSt), [guard, server, session, leadId]);

  useEffect(() => {
    load().catch(() => {});
    const t = setInterval(() => {
      if (!document.hidden) load().catch(() => {});
    }, EVERY);
    return () => clearInterval(t);
  }, [load]);

  if (!st?.available) return null;
  const until = st.until > 0 ? ` sampai ${formatDateTime(st.until)}` : "";
  const label = st.paused ? "Lanjutkan auto balas" : "Jeda auto balas";
  return (
    <Button
      aria-label={label}
      variant="ghost"
      size="sm"
      disabled={busy}
      className={error ? "text-danger" : st.paused ? "text-warn" : "text-accent"}
      title={error || (st.paused ? `Auto balas dijeda${until}. ${st.reason ?? ""} Klik untuk melanjutkan.` : "Auto balas menyala untuk kontak ini. Klik untuk menjeda.")}
      onClick={async () => {
        setBusy(true);
        setError("");
        try {
          await guard(api.PauseAutoReply({ server, session, lead_id: leadId, resume: st.paused }));
          await load();
        } catch (e) {
          setError(errorText(e));
        } finally {
          setBusy(false);
        }
      }}
    >
      {st.paused ? <BotOff /> : <Bot />}
      {/* Teks hanya di layar lebar, supaya nama kontak tidak terpotong. */}
      <span className="hidden 2xl:inline">{label}</span>
    </Button>
  );
}
