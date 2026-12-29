import type { InboxChat, InboxMessage } from "@/lib/api";
import { formatPhone } from "@/lib/utils";

export const chatKey = (c: { server: string; session: string; chat_id: string }) => `${c.server}/${c.session}/${c.chat_id}`;
export const accKey = (a: { server: string; session: string }) => `${a.server}/${a.session}`;

/** Grup WhatsApp: hanya bisa dibaca di sini. */
export const isGroup = (c: Pick<InboxChat, "chat_id">) => c.chat_id.endsWith("@g.us");

/** Pengirim pesan di grup. */
export const senderName = (m: InboxMessage) => m.sender_name || formatPhone(m.sender_phone ?? "") || "Anggota grup";

export function displayName(c: Pick<InboxChat, "lead_name" | "name" | "phone" | "chat_id">) {
  if (isGroup(c)) return c.name || "Grup tanpa nama";
  return c.lead_name || c.name || formatPhone(c.phone) || "Nomor tersembunyi";
}
