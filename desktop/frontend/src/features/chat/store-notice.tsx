// Tombol untuk menyalakan penyimpanan chat (store NOWEB) di nomor lama.

import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent } from "@/components/ui/dialog";
import { api, type Account } from "@/lib/api";
import { useGuard } from "@/lib/session";

export function StoreNotice({ accounts, onDone }: { accounts: Account[]; onDone: () => void }) {
  const guard = useGuard();
  const [target, setTarget] = useState<Account | null>(null);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");

  async function enable(a: Account) {
    setTarget(null);
    setBusy(true);
    setMessage("");
    try {
      await guard(api.EnableChatStore(a.server, a.session));
      setMessage(`Penyimpanan chat ${a.session} dinyalakan. Sesi sedang di-restart, muat ulang sebentar lagi.`);
      onDone();
    } catch (e) {
      setMessage(String(e));
    } finally {
      setBusy(false);
    }
  }

  if (!accounts.length && !message) return null;
  return (
    <div className="shrink-0 space-y-2 border-b border-line px-3 py-2 text-sm">
      {message && <p role="status">{message}</p>}
      {accounts.map((a) => (
        <Button key={a.server + "/" + a.session} size="sm" disabled={busy} onClick={() => setTarget(a)}>
          Nyalakan penyimpanan chat {a.session}
        </Button>
      ))}
      <Dialog open={!!target} onOpenChange={(open) => !open && setTarget(null)}>
        <DialogContent
          title={`Nyalakan penyimpanan chat ${target?.session ?? ""}?`}
          description="WAHA akan me-restart sesi ini sebentar. Chat baru akan tampil di sini. Riwayat lama mungkin baru muncul setelah nomor di-logout lalu di-scan QR ulang di halaman Nomor WhatsApp."
        >
          <div className="flex justify-end gap-2">
            <DialogClose asChild>
              <Button>Batal</Button>
            </DialogClose>
            <Button variant="primary" onClick={() => target && void enable(target)}>
              Nyalakan
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
