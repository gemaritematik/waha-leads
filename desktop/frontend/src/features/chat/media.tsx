// Media di gelembung pesan: gambar dimuat sendiri saat terlihat, video dan
// suara saat diputar, dokumen saat diklik.

import { Download, FileText, Image, LoaderCircle, Mic, Play } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent } from "@/components/ui/dialog";
import { api, errorText, type InboxMessage } from "@/lib/api";
import { useGuard } from "@/lib/session";

/** Chat tempat pesannya berada. */
export interface MediaSource {
  server: string;
  session: string;
  chat_id: string;
}

type Kind = "image" | "video" | "audio" | "file";
type Loaded = { url: string; type: string };

const kindOf = (type: string): Kind =>
  type.startsWith("image/") ? "image" : type.startsWith("video/") ? "video" : type.startsWith("audio/") ? "audio" : "file";

const LABEL: Record<Kind, string> = { image: "Gambar", video: "Putar video", audio: "Putar pesan suara", file: "Unduh dokumen" };
const ICON = { image: Image, video: Play, audio: Mic, file: FileText };

// Paling banyak tiga unduhan sekaligus: tiap media diambil WAHA dari WhatsApp.
let running = 0;
const waiting: (() => void)[] = [];
async function queued<T>(job: () => Promise<T>): Promise<T> {
  if (running >= 3) await new Promise<void>((r) => waiting.push(r));
  else running++;
  try {
    return await job();
  } finally {
    const next = waiting.shift();
    if (next) next();
    else running--;
  }
}

function save(url: string, name: string) {
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
}

export function MediaView({ m, source }: { m: InboxMessage; source: MediaSource }) {
  const guard = useGuard();
  const [media, setMedia] = useState<Loaded | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [zoom, setZoom] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const alive = useRef(true);
  const url = useRef("");
  const { server, session } = source;
  const chat = m.chat_id || source.chat_id;

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
      if (url.current) URL.revokeObjectURL(url.current);
    };
  }, []);

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const r = await queued(async () => (alive.current ? guard(api.InboxMedia(server, session, chat, m.id)) : null));
      if (!r) return null;
      if (!alive.current) {
        URL.revokeObjectURL(r.url);
        return null;
      }
      url.current = r.url;
      setMedia(r);
      return r;
    } catch (e) {
      if (alive.current) setError(errorText(e));
      return null;
    } finally {
      if (alive.current) setLoading(false);
    }
  }, [guard, server, session, chat, m.id]);

  // Jenis yang tidak diketahui ikut dimuat: hampir selalu gambar.
  const auto = !m.media_type || kindOf(m.media_type) === "image";
  useEffect(() => {
    if (!auto || !box.current) return;
    const io = new IntersectionObserver(
      (seen) => {
        if (!seen.some((s) => s.isIntersecting)) return;
        io.disconnect();
        void load();
      },
      { rootMargin: "300px" },
    );
    io.observe(box.current);
    return () => io.disconnect();
  }, [auto, load]);

  const kind = kindOf(media?.type || m.media_type || "image/");
  const name = m.media_name || `${kind === "file" ? "dokumen" : "media"}-${m.id.split("_").pop()}`;
  const Icon = loading ? LoaderCircle : kind === "file" && media ? Download : ICON[kind];
  const click = async () => {
    const r = media ?? (await load());
    if (r && kindOf(r.type) === "file") save(r.url, name);
  };

  return (
    <div ref={box} className="mb-1" data-media={kind}>
      {media && kind === "image" ? (
        <button onClick={() => setZoom(true)} title="Perbesar gambar" className="block">
          <img src={media.url} alt="Gambar di chat" className="max-h-60 min-h-10 max-w-full rounded-[6px]" />
        </button>
      ) : media && kind === "video" ? (
        <video src={media.url} controls autoPlay className="max-h-72 max-w-full rounded-[6px]" />
      ) : media && kind === "audio" ? (
        <audio src={media.url} controls autoPlay className="w-[260px] max-w-full" />
      ) : (
        <button
          onClick={() => void click()}
          disabled={loading}
          className="flex w-full min-w-[200px] items-center gap-2 rounded-[6px] bg-black/[0.04] px-2.5 py-2 text-left hover:bg-black/[0.08]"
        >
          <Icon className={loading ? "size-5 shrink-0 animate-spin text-ink-3" : "size-5 shrink-0 text-ink-3"} aria-hidden />
          <span className="min-w-0 flex-1 truncate text-[13px]">
            {loading ? "Memuat…" : error ? "Coba lagi" : kind === "file" && m.media_name ? m.media_name : LABEL[kind]}
          </span>
        </button>
      )}
      {error && <div className="mt-1 text-xs text-danger">{error}</div>}
      {media && kind === "image" && (
        <Dialog open={zoom} onOpenChange={setZoom}>
          <DialogContent className="w-auto max-w-[92vw]" title="Gambar">
            <img src={media.url} alt="Gambar di chat, diperbesar" className="max-h-[72vh] max-w-full rounded-[4px]" />
            <div className="mt-3 flex justify-end gap-2">
              <Button onClick={() => save(media.url, name)}>
                <Download />
                Unduh
              </Button>
              <DialogClose asChild>
                <Button variant="primary">Tutup</Button>
              </DialogClose>
            </div>
          </DialogContent>
        </Dialog>
      )}
    </div>
  );
}
