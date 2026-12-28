import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import type { GmCharacter, GmItem, MailAttachment, MailTargetMode } from "../../api/types";
import { kindForCategory } from "../../lib/gm";
import { useAuth } from "../../state/AuthContext";

export type CharacterRef = Pick<GmCharacter, "cid" | "uid" | "name" | "account" | "is_bot">;

export function characterRef({ cid, uid, name, account, is_bot }: CharacterRef): CharacterRef {
  return { cid, uid, name, account, is_bot };
}
export const characterName = (c: Pick<CharacterRef, "cid" | "name">) => c.name || `CID ${c.cid}`;

export interface DraftAttachment extends Required<MailAttachment> {
  key: string;
  name: string;
  category: string;
}
export interface MailDraft {
  title: string;
  body: string;
  attachments: DraftAttachment[];
}
interface GmState {
  queue: CharacterRef[];
  recipient: CharacterRef | null;
  single: MailDraft;
  batch: MailDraft & { targetMode: MailTargetMode; excludeBots: boolean };
  bagTarget: CharacterRef | null;
}
type DraftName = "single" | "batch";

interface GmValue extends GmState {
  patch: (next: Partial<GmState>) => void;
  enqueue: (characters: CharacterRef[]) => number;
  dequeue: (cid: number) => void;
  setDraft: (draft: DraftName, next: Partial<GmState["batch"]>) => void;
  addItem: (draft: DraftName, item: GmItem) => void;
}

const EMPTY_DRAFT: MailDraft = { title: "", body: "", attachments: [] };
const EMPTY: GmState = {
  queue: [],
  recipient: null,
  single: EMPTY_DRAFT,
  batch: { ...EMPTY_DRAFT, targetMode: "selected", excludeBots: true },
  bagTarget: null,
};

export function newAttachment(fields: Partial<DraftAttachment> = {}): DraftAttachment {
  return {
    name: "",
    category: "",
    kind: "basic",
    item_id: 0,
    count: 1,
    upgrade: 0,
    amplify_option: 0,
    amplify_value: 0,
    seperate_upgrade: 0,
    grade: 0,
    enchant_card_id: 0,
    seal_flag: false,
    gold: 0,
    ...fields,
    // crypto.randomUUID is missing outside secure contexts, such as plain HTTP on a LAN address.
    key: `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`,
  };
}
export const attachmentFromItem = (item: GmItem) =>
  newAttachment({ item_id: item.item_id, name: item.name, category: item.category, kind: kindForCategory(item.category) });

function load(key: string): GmState {
  try {
    const saved = JSON.parse(sessionStorage.getItem(key) ?? "null") as Partial<GmState> | null;
    if (saved && Array.isArray(saved.queue) && saved.single && saved.batch) return { ...EMPTY, ...saved };
  } catch {}
  return EMPTY;
}

const GmContext = createContext<GmValue | null>(null);

export function GmProvider({ children }: { children: ReactNode }) {
  const { actor } = useAuth();
  const storageKey = `aradgate.gm.v1.${actor?.name ?? ""}`;
  const [state, setState] = useState(() => load(storageKey));

  useEffect(() => {
    try {
      sessionStorage.setItem(storageKey, JSON.stringify(state));
    } catch {}
  }, [storageKey, state]);

  const patch = useCallback((next: Partial<GmState>) => setState((s) => ({ ...s, ...next })), []);
  const setDraft = useCallback<GmValue["setDraft"]>(
    (draft, next) => setState((s) => ({ ...s, [draft]: { ...s[draft], ...next } })),
    [],
  );
  const addItem = useCallback<GmValue["addItem"]>(
    (draft, item) =>
      setState((s) => ({
        ...s,
        [draft]: { ...s[draft], attachments: [...s[draft].attachments, attachmentFromItem(item)] },
      })),
    [],
  );
  const dequeue = useCallback(
    (cid: number) => setState((s) => ({ ...s, queue: s.queue.filter((c) => c.cid !== cid) })),
    [],
  );

  const value = useMemo<GmValue>(
    () => ({
      ...state,
      patch,
      setDraft,
      addItem,
      dequeue,
      enqueue: (characters) => {
        const known = new Set(state.queue.map((c) => c.cid));
        const fresh = characters.filter((c) => !known.has(c.cid)).map(characterRef);
        if (fresh.length > 0) patch({ queue: [...state.queue, ...fresh] });
        return fresh.length;
      },
    }),
    [state, patch, setDraft, addItem, dequeue],
  );
  return <GmContext.Provider value={value}>{children}</GmContext.Provider>;
}

export function useGm(): GmValue {
  const value = useContext(GmContext);
  if (!value) throw new Error("useGm must be used inside GmProvider");
  return value;
}
