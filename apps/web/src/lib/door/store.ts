// The door device's offline store (IndexedDB, design D6/D7; review D-f): one object store per kind
// of record, keyed by [event, key], so a scan writes two small records (its pending upload and the
// admission) instead of the whole event. Everything of an event is wiped when the device is revoked,
// denied, signed out or the event ended 12 hours ago (review D-d).
import { emptyState, type DoorState, type Entry, type TicketInfo } from "./verify";

export type PendingScan = { id: string; ticketId: string; generation: number; scannedAt: string };
export type LogLine = { at: number; ok: boolean; reason: string; product?: string; name?: string | null; day?: string | null; entry?: Entry };
export type Device = { deviceId: string; gate: string; prepared: boolean; token: string; tokenExpiresAt: string };

type Meta = {
  eventId: string;
  device: Device;
  keys: [number, number[]][];
  offsetMs: number | null;
  lastSyncAt: number | null;
  cursor: number;
  revoked: [string, { minGen: number; reason: string }][];
  suspended: string[];
  conflicts: DoorState["conflicts"];
  products: DoorState["products"];
  tz: string;
  endsAt: string | null;
  /** Scans this device refused offline since the last upload, by reason. */
  refused: Record<string, number>;
};

const DB = "eps-door";
const VERSION = 2;
const STORES = ["meta", "tickets", "admitted", "pending", "log"] as const;

function open(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const r = indexedDB.open(DB, VERSION);
    r.onupgradeneeded = () => {
      const db = r.result;
      for (const n of Array.from(db.objectStoreNames)) db.deleteObjectStore(n); // version 1's single store
      db.createObjectStore("meta", { keyPath: "eventId" });
      for (const n of ["tickets", "admitted", "pending", "log"]) db.createObjectStore(n);
    };
    r.onsuccess = () => resolve(r.result);
    r.onerror = () => reject(r.error);
  });
}

let dbp: Promise<IDBDatabase> | null = null;
function db(): Promise<IDBDatabase> {
  if (!dbp) dbp = open().catch((e) => {
    dbp = null;
    throw e;
  });
  return dbp;
}

const range = (eventId: string) => IDBKeyRange.bound([eventId, ""], [eventId, "￿"]);

function all<T>(d: IDBDatabase, store: string, eventId: string): Promise<[string, T][]> {
  return new Promise((resolve, reject) => {
    const out: [string, T][] = [];
    const req = d.transaction(store).objectStore(store).openCursor(range(eventId));
    req.onsuccess = () => {
      const c = req.result;
      if (!c) return resolve(out);
      out.push([(c.key as string[])[1], c.value as T]);
      c.continue();
    };
    req.onerror = () => reject(req.error);
  });
}

function write(d: IDBDatabase, stores: string[], f: (tx: IDBTransaction) => void): Promise<void> {
  return new Promise((resolve, reject) => {
    const tx = d.transaction(stores, "readwrite");
    f(tx);
    tx.oncomplete = () => resolve();
    tx.onerror = () => reject(tx.error);
    tx.onabort = () => reject(tx.error);
  });
}

export type Loaded = { state: DoorState; device: Device; pending: PendingScan[]; log: LogLine[]; endsAt: string | null; refused: Record<string, number> };

export async function load(eventId: string): Promise<Loaded | null> {
  const d = await db();
  const meta = await new Promise<Meta | undefined>((resolve, reject) => {
    const r = d.transaction("meta").objectStore("meta").get(eventId);
    r.onsuccess = () => resolve(r.result as Meta | undefined);
    r.onerror = () => reject(r.error);
  });
  if (!meta) return null;
  const state = emptyState(eventId);
  state.keys = new Map(meta.keys.map(([k, v]) => [k, new Uint8Array(v)]));
  state.offsetMs = meta.offsetMs;
  state.lastSyncAt = meta.lastSyncAt;
  state.cursor = meta.cursor;
  state.revoked = new Map(meta.revoked);
  state.suspended = new Set(meta.suspended);
  state.conflicts = meta.conflicts;
  state.products = meta.products;
  state.tz = meta.tz;
  state.tickets = new Map(await all<TicketInfo>(d, "tickets", eventId));
  state.admitted = new Map(await all<Entry>(d, "admitted", eventId));
  const pending = (await all<PendingScan>(d, "pending", eventId)).map(([, v]) => v);
  const log = (await all<LogLine>(d, "log", eventId)).map(([, v]) => v).sort((a, b) => a.at - b.at).slice(-50);
  return { state, device: meta.device, pending, log, endsAt: meta.endsAt, refused: meta.refused ?? {} };
}

/** The event's small record (keys, clock, cursor, revocations, device): after a sync. */
export async function saveMeta(l: Loaded): Promise<void> {
  const s = l.state;
  const meta: Meta = {
    eventId: s.eventId,
    device: l.device,
    keys: [...s.keys].map(([k, v]) => [k, Array.from(v)]),
    offsetMs: s.offsetMs,
    lastSyncAt: s.lastSyncAt,
    cursor: s.cursor,
    revoked: [...s.revoked],
    suspended: [...s.suspended],
    conflicts: s.conflicts.slice(-200),
    products: s.products,
    tz: s.tz,
    endsAt: l.endsAt,
    refused: l.refused,
  };
  const d = await db();
  await write(d, ["meta"], (tx) => tx.objectStore("meta").put(meta));
}

/** Manifest or feed changes of some tickets. */
export async function putTickets(eventId: string, items: [string, TicketInfo][], admitted: [string, Entry][] = []): Promise<void> {
  if (!items.length && !admitted.length) return;
  const d = await db();
  await write(d, ["tickets", "admitted"], (tx) => {
    for (const [k, v] of items) tx.objectStore("tickets").put(v, [eventId, k]);
    for (const [k, v] of admitted) tx.objectStore("admitted").put(v, [eventId, k]);
  });
}

/** A scan: its admission (if admitted), its pending upload and its log line, in one transaction. */
export async function recordScan(eventId: string, line: LogLine, admitted?: { ticketId: string; entry: Entry; pending: PendingScan }): Promise<void> {
  const d = await db();
  await write(d, ["admitted", "pending", "log"], (tx) => {
    if (admitted) {
      tx.objectStore("admitted").put(admitted.entry, [eventId, admitted.ticketId]);
      tx.objectStore("pending").put(admitted.pending, [eventId, admitted.pending.id]);
    }
    tx.objectStore("log").put(line, [eventId, `${String(line.at).padStart(15, "0")}-${Math.random().toString(36).slice(2, 8)}`]);
  });
}

export async function removePending(eventId: string, ids: string[]): Promise<void> {
  if (!ids.length) return;
  const d = await db();
  await write(d, ["pending"], (tx) => {
    for (const id of ids) tx.objectStore("pending").delete([eventId, id]);
  });
}

/** Wipes everything this device keeps of an event (and the door page's cache). */
export async function forget(eventId: string): Promise<void> {
  const d = await db();
  await write(d, [...STORES], (tx) => {
    tx.objectStore("meta").delete(eventId);
    for (const n of ["tickets", "admitted", "pending", "log"]) tx.objectStore(n).delete(range(eventId));
  });
  try {
    for (const k of await caches.keys()) if (k.startsWith("eps-door-")) await caches.delete(k);
  } catch {
    // no Cache Storage here
  }
}
