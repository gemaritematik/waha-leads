// Konfirmasi hapus chat atau leads.

import { useState, type ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent } from "@/components/ui/dialog";

export const DELETE_LEADS_INFO =
  "Data leads, catatan, jadwal follow up, dan riwayat chat yang tercatat dihapus permanen. Chat di WhatsApp tidak dihapus. " +
  "Kalau kontak ini mengirim pesan lagi, atau nomornya diimpor lagi, ia masuk sebagai leads baru dan bisa ikut antrian auto kirim, kecuali pernah membalas STOP.";

export const DELETE_CHAT_INFO =
  "Riwayat chat ini dihapus dari dashboard. Chat di WhatsApp (HP) tidak dihapus, dan leads-nya tetap ada. " +
  "Kalau ada pesan baru, chat muncul lagi berisi pesan baru saja.";

export function DeleteDialog({
  open,
  title,
  description,
  confirmLabel,
  onClose,
  onConfirm,
}: {
  open: boolean;
  title: string;
  description: ReactNode;
  confirmLabel: string;
  onClose: () => void;
  /** Gagal = lempar error; dialog tetap terbuka dan menampilkannya. */
  onConfirm: () => Promise<void>;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  function close() {
    setError("");
    onClose();
  }

  async function run() {
    setBusy(true);
    setError("");
    try {
      await onConfirm();
      close();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(o) => !o && !busy && close()}>
      <DialogContent title={title} description={description}>
        {error && (
          <p role="alert" className="mb-3 text-danger">
            {error}
          </p>
        )}
        <div className="flex justify-end gap-2">
          <DialogClose asChild>
            <Button disabled={busy}>Batal</Button>
          </DialogClose>
          <Button variant="danger" disabled={busy} onClick={() => void run()}>
            {busy ? "Menghapus…" : confirmLabel}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
