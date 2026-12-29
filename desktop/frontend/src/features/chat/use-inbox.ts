// Nomor yang tampil di Chat, daftar chat pribadinya, dan daftar grupnya,
// diperbarui berkala.

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, errorText, type Account, type InboxChat } from "@/lib/api";
import { useGuard } from "@/lib/session";
import type { Tab } from "./chat-list";

const CHATS_EVERY = 30_000;

export function useInbox() {
  const guard = useGuard();
  const [accounts, setAccounts] = useState<Account[] | null>(null);
  const [filter, setFilter] = useState(""); // "" = semua nomor, selain itu "server/session"
  const [chats, setChats] = useState<InboxChat[]>([]);
  const [warnings, setWarnings] = useState<string[]>([]);
  const [needStore, setNeedStore] = useState<Account[]>([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    guard(api.InboxAccounts())
      .then((a) => setAccounts(a ?? []))
      .catch((e) => {
        setAccounts([]);
        setError(errorText(e));
      });
  }, [guard]);

  const [fServer, fSession] = useMemo(() => {
    if (!filter) return ["", ""];
    const i = filter.indexOf("/");
    return [filter.slice(0, i), filter.slice(i + 1)];
  }, [filter]);

  // Grup hanya dimuat selama tab Grup dibuka, supaya WAHA tidak dibebani terus.
  const [tab, setTab] = useState<Tab>("all");
  const [groups, setGroups] = useState<InboxChat[] | null>(null);
  const [groupWarnings, setGroupWarnings] = useState<string[]>([]);
  const [groupNeedStore, setGroupNeedStore] = useState<Account[]>([]);
  const [groupError, setGroupError] = useState("");
  const [groupLoading, setGroupLoading] = useState(false);
  const wanted = useRef(""); // filter yang sedang dilihat; jawaban filter lama dibuang

  const loadGroups = useCallback(
    async (quiet = false) => {
      if (!quiet) setGroupLoading(true);
      try {
        const r = await guard(api.InboxGroups(fServer, fSession));
        if (wanted.current !== filter) return;
        setGroups(r.chats ?? []);
        setGroupWarnings(r.warnings ?? []);
        setGroupNeedStore(r.need_store ?? []);
        setGroupError("");
      } catch (e) {
        if (wanted.current === filter) setGroupError(errorText(e));
      } finally {
        if (wanted.current === filter && !quiet) setGroupLoading(false);
      }
    },
    [guard, filter, fServer, fSession],
  );

  useEffect(() => {
    wanted.current = filter;
    setGroups(null);
    setGroupWarnings([]);
    setGroupNeedStore([]);
    setGroupError("");
  }, [filter]);

  useEffect(() => {
    if (!accounts?.length || tab !== "groups") return;
    void loadGroups();
    const t = setInterval(() => {
      if (!document.hidden) void loadGroups(true);
    }, CHATS_EVERY);
    return () => clearInterval(t);
  }, [accounts, tab, loadGroups]);

  const load = useCallback(
    async (quiet = false) => {
      if (!quiet) setLoading(true);
      try {
        const r = await guard(api.InboxChats(fServer, fSession));
        setChats(r.chats ?? []);
        setWarnings(r.warnings ?? []);
        setNeedStore(r.need_store ?? []);
        setError("");
      } catch (e) {
        setError(errorText(e));
      } finally {
        if (!quiet) setLoading(false);
      }
    },
    [guard, fServer, fSession],
  );

  // Daftar chat: muat saat nomor berganti, lalu perbarui berkala (tab terlihat saja).
  useEffect(() => {
    if (!accounts?.length) return;
    void load();
    const t = setInterval(() => {
      if (!document.hidden) void load(true);
    }, CHATS_EVERY);
    return () => clearInterval(t);
  }, [accounts, load]);

  const multi = !fSession && (accounts?.length ?? 0) > 1;

  // Keterangan daftar mengikuti tab yang dibuka.
  const view =
    tab === "groups"
      ? { warnings: groupWarnings, needStore: groupNeedStore, error: groupError, loading: groupLoading, reload: () => void loadGroups() }
      : { warnings, needStore, error, loading, reload: () => void load() };

  return { accounts, filter, setFilter, tab, setTab, multi, chats, setChats, groups, ...view };
}
