// Konfirmasi menyalakan penyimpanan chat (store NOWEB); dipakai di Chat dan Server WAHA.

import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent } from "@/components/ui/dialog";
import type { Account } from "@/lib/api";

export const storeEnabledText = (session: string) =>
  `Penyimpanan chat ${session} dan full sync dinyalakan. Sesi sedang di-restart, muat ulang sebentar lagi. Kalau riwayat lama belum muncul, logout lalu scan QR ulang di halaman Nomor WhatsApp.`;

export function StoreDialog({
  target,
  onClose,
  onConfirm,
}: {
  target: Account | null;
  onClose: () => void;
  onConfirm: (a: Account) => void;
}) {
  return (
    <Dialog open={!!target} onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        title={`Nyalakan ${target?.chat_store === "no_full_sync" ? "full sync" : "penyimpanan chat dan full sync"} ${target?.session ?? ""}?`}
        description="WAHA akan me-restart sesi ini sebentar. Chat baru akan tampil di halaman Chat. Full sync menarik riwayat lebih panjang dan memakai disk lebih banyak. WAHA menarik riwayat saat QR di-scan, jadi riwayat lama mungkin baru muncul setelah nomor di-logout lalu di-scan QR ulang di halaman Nomor WhatsApp."
      >
        <div className="flex justify-end gap-2">
          <DialogClose asChild>
            <Button>Batal</Button>
          </DialogClose>
          <Button variant="primary" onClick={() => target && onConfirm(target)}>
            Nyalakan
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
