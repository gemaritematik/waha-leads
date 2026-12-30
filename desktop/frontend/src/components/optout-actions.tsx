// Memutuskan permintaan berhenti: izinkan lagi, atau pastikan memang berhenti.

import { useState } from "react";
import { Button } from "@/components/ui/button";
import { api, errorText, type OptOut } from "@/lib/api";
import { useGuard } from "@/lib/session";

export function OptOutActions({ entry, onDone }: { entry: OptOut; onDone: () => void }) {
  const guard = useGuard();
  const [busy, setBusy] = useState(false);
  const [sure, setSure] = useState(false);
  const [error, setError] = useState("");

  async function run(job: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await guard(job());
      onDone();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
      setSure(false);
    }
  }
  // Yang sudah pasti STOP ditanya sekali lagi sebelum dibatalkan.
  const allow = () => (entry.review || sure ? run(() => api.AllowContact(entry.phone)) : setSure(true));
  return (
    <div>
      <div className="flex flex-wrap items-center gap-2">
        <Button size="sm" disabled={busy} onClick={() => void allow()}>
          {entry.review ? "Bukan, boleh dihubungi" : sure ? "Ya, batalkan STOP" : "Batalkan STOP"}
        </Button>
        {entry.review && (
          <Button size="sm" variant="danger-outline" disabled={busy} onClick={() => void run(() => api.ConfirmOptOut(entry.phone))}>
            Ya, minta berhenti
          </Button>
        )}
        {sure && (
          <Button size="sm" variant="ghost" disabled={busy} onClick={() => setSure(false)}>
            Tidak jadi
          </Button>
        )}
      </div>
      {error && <p className="mt-1 text-sm text-danger">{error}</p>}
    </div>
  );
}
