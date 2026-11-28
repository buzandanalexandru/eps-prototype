"use client";
// The door page (G2, design D5 to D8, review D-d to D-g): a phone of the organiser's door staff
// that, once prepared online, checks rotating codes with no network (signature, event, time window
// by the corrected clock, revocations, suspensions, the ticket's day, one entry per ticket),
// shows the result at once and then stores the scan (two small IndexedDB records), uploads scans
// idempotently and syncs the event's door feed every 30 seconds while online. It reads codes with
// the camera or from an image through BarcodeDetector where the browser has it, else through
// jsQR. A revoked, denied or signed-out device, or one 12 hours after the event, forgets everything.
import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslations } from "next-intl";
import { applyFeed, applyManifest, admit, checkScan, correctedNow, emptyState, recordSync, syncAge, type FeedRow, type ManifestItem, type ScanResult } from "@/lib/door/verify";
import { forget, load, putTickets, recordScan, removePending, saveMeta, type Loaded, type LogLine } from "@/lib/door/store";
import { fromBase64Url } from "@/lib/tickets/token";
import { fmtDay } from "@/lib/trip/format";
import { call, type Answer } from "./api";

type KeysAnswer = { serverTime: string; keys: { keyId: number; publicKey: string }[] };
type SyncAnswer = {
  serverTime: string;
  cursor: number;
  more: boolean;
  feed: FeedRow[];
  manifest?: ManifestItem[];
  manifestNext?: string;
  products?: Record<string, { ro: string; en: string }>;
  event?: { name: { ro: string; en: string }; timezone: string; endsAt: string };
  deviceToken: string;
  deviceTokenExpiresAt: string;
};
type DeviceAnswer = { deviceId: string; gate: string; deviceToken: string; deviceTokenExpiresAt: string };
type Detector = { detect: (src: CanvasImageSource | ImageBitmap) => Promise<{ rawValue: string }[]> };
type JsQR = (data: Uint8ClampedArray, w: number, h: number, o?: { inversionAttempts?: "dontInvert" | "attemptBoth" }) => { data: string } | null;

const SYNC_EVERY_MS = 30_000;
const REPEAT_QUIET_MS = 10_000;
const RESULT_MS = 1800;
const WIPE_AFTER_END_MS = 12 * 3600_000;

function fmtClock(ms: number, locale: string, tz: string) {
  try {
    return new Intl.DateTimeFormat(locale === "ro" ? "ro-RO" : "en-GB", { hour: "2-digit", minute: "2-digit", hour12: false, timeZone: tz }).format(new Date(ms));
  } catch {
    return new Date(ms).toISOString().slice(11, 16);
  }
}

function beep(ok: boolean) {
  try {
    const AC = window.AudioContext ?? (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
    if (!AC) return;
    const ctx = new AC();
    const o = ctx.createOscillator();
    o.frequency.value = ok ? 880 : 220;
    o.connect(ctx.destination);
    o.start();
    o.stop(ctx.currentTime + (ok ? 0.12 : 0.35));
    o.onended = () => void ctx.close();
  } catch {
    // no sound on this device
  }
  try {
    navigator.vibrate?.(ok ? 80 : [200, 80, 200]);
  } catch {
    // no vibration
  }
}

/** A frame or picture as pixels for jsQR (at most 800 px wide). */
function pixels(src: CanvasImageSource, w: number, h: number): ImageData | null {
  if (!w || !h) return null;
  const scale = Math.min(1, 800 / w);
  const c = document.createElement("canvas");
  c.width = Math.round(w * scale);
  c.height = Math.round(h * scale);
  const g = c.getContext("2d", { willReadFrequently: true });
  if (!g) return null;
  g.drawImage(src, 0, 0, c.width, c.height);
  return g.getImageData(0, 0, c.width, c.height);
}

export function DoorApp({ eventId, locale }: { eventId: string; locale: "ro" | "en" }) {
  const t = useTranslations("door");
  const data = useRef<Loaded | null>(null);
  const [view, setView] = useState<Loaded | null>(null);
  const [phase, setPhase] = useState<"loading" | "unprepared" | "preparing" | "ready" | "denied" | "closed" | "revoked">("loading");
  const [gate, setGate] = useState("Gate A");
  const [progress, setProgress] = useState(0);
  const [online, setOnline] = useState(true);
  const [now, setNow] = useState(() => Date.now());
  const [result, setResult] = useState<(ScanResult & { at: number }) | null>(null);
  const showing = useRef(false);
  const [code, setCode] = useState("");
  const [camera, setCamera] = useState(false);
  const [hasDetector, setHasDetector] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const syncing = useRef(false);
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const streamRef = useRef<MediaStream | null>(null);
  const lastAdmit = useRef(new Map<string, number>());
  const lastCode = useRef<{ code: string; at: number } | null>(null);

  const refresh = () => setView(data.current ? { ...data.current } : null);

  /** Forgets the device's data of this event (revoked, denied, signed out, event over). */
  const wipe = useCallback(
    async (to: "denied" | "unprepared" | "closed" | "revoked") => {
      await forget(eventId).catch(() => undefined);
      data.current = null;
      setView(null);
      setPhase(to);
    },
    [eventId],
  );

  const deviceCall = useCallback(<T,>(method: "GET" | "POST", path: string, body?: unknown): Promise<Answer<T>> => {
    const tok = data.current?.device.token ?? "";
    return call<T>(method, `/api/door/events/${eventId}/${path}`, body, { "X-EPS-Door-Device": tok });
  }, [eventId]);

  /** A refused answer ends the device (review D-d). */
  const refused = useCallback(
    async (status: number, code?: string) => {
      if (status === 401 || status === 404) {
        // EPS-DOOR-DEVICE: this device's registration was revoked or has lapsed.
        await wipe(code === "EPS-DOOR-DEVICE" ? "revoked" : "denied");
        return true;
      }
      if (status === 403 && code === "EPS-DOOR-CLOSED") {
        await wipe("closed");
        return true;
      }
      return false;
    },
    [wipe],
  );

  // ---- sync: upload waiting scans (and the refusals' counts), then the feed since the cursor
  const sync = useCallback(async () => {
    const d = data.current;
    if (!d || !d.device.prepared || syncing.current) return;
    syncing.current = true;
    try {
      while (d.pending.length > 0 || Object.keys(d.refused).length > 0) {
        const batch = d.pending.slice(0, 200);
        const counts = { ...d.refused };
        const r = await deviceCall<{ results: { id: string; result: string; reason?: string }[] }>("POST", "door/scans", { scans: batch, rejected: counts });
        if (r.status !== 200) {
          await refused(r.status, r.body.code);
          break;
        }
        const done = r.body.results.map((x) => x.id);
        d.pending = d.pending.filter((p) => !done.includes(p.id));
        for (const k of Object.keys(counts)) {
          d.refused[k] = (d.refused[k] ?? 0) - counts[k];
          if (d.refused[k] <= 0) delete d.refused[k];
        }
        await removePending(eventId, done).catch(() => undefined);
        await saveMeta(d).catch(() => undefined);
        refresh();
        if (batch.length === 0) break;
      }
      for (let i = 0; i < 20 && data.current === d; i++) {
        const sent = Date.now();
        const r = await deviceCall<SyncAnswer>("GET", `door-sync?since=${d.state.cursor}`);
        const got = Date.now();
        if (r.status !== 200) {
          await refused(r.status, r.body.code);
          break;
        }
        const changed = applyFeed(d.state, r.body.feed);
        recordSync(d.state, r.body.serverTime, sent, got);
        if (r.body.deviceToken) d.device = { ...d.device, token: r.body.deviceToken, tokenExpiresAt: r.body.deviceTokenExpiresAt };
        const items = [...changed].filter((id) => d.state.tickets.has(id)).map((id) => [id, d.state.tickets.get(id)!] as [string, NonNullable<ReturnType<typeof d.state.tickets.get>>]);
        const adm = [...changed].filter((id) => d.state.admitted.has(id)).map((id) => [id, d.state.admitted.get(id)!] as [string, NonNullable<ReturnType<typeof d.state.admitted.get>>]);
        await putTickets(eventId, items, adm).catch(() => undefined);
        await saveMeta(d).catch(() => undefined);
        refresh();
        if (!r.body.more) break;
      }
    } finally {
      syncing.current = false;
    }
  }, [eventId, deviceCall, refused]);

  useEffect(() => {
    let alive = true;
    void load(eventId)
      .then(async (l) => {
        if (!alive) return;
        if (l && l.endsAt && Date.now() > Date.parse(l.endsAt) + WIPE_AFTER_END_MS) {
          await wipe("unprepared");
          return;
        }
        if (l && l.device.prepared) {
          data.current = l;
          setView({ ...l });
          setGate(l.device.gate);
          setPhase("ready");
        } else setPhase("unprepared");
      })
      .catch(() => alive && setPhase("unprepared"));
    if ("serviceWorker" in navigator) navigator.serviceWorker.register("/door-sw.js", { scope: "/door/" }).catch(() => undefined);
    const first = window.setTimeout(() => {
      setOnline(navigator.onLine);
      setHasDetector("BarcodeDetector" in window);
    }, 0);
    const on = () => setOnline(true);
    const off = () => setOnline(false);
    window.addEventListener("online", on);
    window.addEventListener("offline", off);
    const tick = window.setInterval(() => setNow(Date.now()), 5000);
    return () => {
      alive = false;
      window.removeEventListener("online", on);
      window.removeEventListener("offline", off);
      window.clearInterval(tick);
      window.clearTimeout(first);
    };
  }, [eventId, wipe]);

  useEffect(() => {
    if (phase !== "ready" || !online) return;
    const first = window.setTimeout(() => void sync(), 0);
    const id = window.setInterval(() => void sync(), SYNC_EVERY_MS);
    return () => {
      window.clearTimeout(first);
      window.clearInterval(id);
    };
  }, [phase, online, sync]);

  // ---- prepare: device and token, keys, manifest pages, server time; keep the page offline
  const prepare = async () => {
    setError(null);
    setPhase("preparing");
    setProgress(0);
    const dev = await call<DeviceAnswer>("POST", `/api/door/events/${eventId}/door/devices`, { gate });
    if (dev.status === 404 || dev.status === 401) return setPhase("denied");
    if (dev.status === 403 && dev.body.code === "EPS-DOOR-CLOSED") return setPhase("closed");
    if (dev.status !== 201) {
      setError(t("unreachable"));
      return setPhase("unprepared");
    }
    const keys = await call<KeysAnswer>("GET", "/api/fan/ticket-keys");
    if (keys.status !== 200) {
      setError(t("unreachable"));
      return setPhase("unprepared");
    }
    const state = emptyState(eventId);
    for (const k of keys.body.keys) {
      const raw = fromBase64Url(k.publicKey);
      if (raw && raw.length === 32) state.keys.set(k.keyId, raw);
    }
    const l: Loaded = { state, device: { deviceId: dev.body.deviceId, gate: dev.body.gate, prepared: false, token: dev.body.deviceToken, tokenExpiresAt: dev.body.deviceTokenExpiresAt }, pending: [], log: [], endsAt: null, refused: {} };
    data.current = l;
    let after = "";
    for (let page = 0; page < 200; page++) {
      const sent = Date.now();
      const r = await deviceCall<SyncAnswer>("GET", `door-sync?manifest=true${after ? `&after=${after}` : ""}`);
      const got = Date.now();
      if (r.status !== 200) {
        if (!(await refused(r.status, r.body.code))) {
          setError(t("unreachable"));
          setPhase("unprepared");
        }
        data.current = null;
        return;
      }
      if (page === 0) {
        state.cursor = r.body.cursor;
        state.products = r.body.products ?? {};
        if (r.body.event) {
          state.products["__event"] = r.body.event.name;
          state.tz = r.body.event.timezone || state.tz;
          l.endsAt = r.body.event.endsAt ?? null;
        }
      }
      applyManifest(state, r.body.manifest ?? []);
      recordSync(state, r.body.serverTime, sent, got);
      if (r.body.deviceToken) l.device = { ...l.device, token: r.body.deviceToken, tokenExpiresAt: r.body.deviceTokenExpiresAt };
      setProgress(state.tickets.size);
      if (!r.body.manifestNext) break;
      after = r.body.manifestNext;
    }
    l.device.prepared = true;
    await putTickets(eventId, [...state.tickets], [...state.admitted]).catch(() => undefined);
    await saveMeta(l).catch(() => undefined);
    // The decoder is loaded now, so the offline page has it too.
    await import("jsqr").catch(() => undefined);
    try {
      const reg = await navigator.serviceWorker?.ready;
      const urls = [window.location.pathname, ...performance.getEntriesByType("resource").map((e) => e.name).filter((u) => u.startsWith(window.location.origin) && new URL(u).pathname.startsWith("/_next/static/"))];
      reg?.active?.postMessage({ type: "cache", urls });
    } catch {
      // without a service worker the page still works while it stays open
    }
    refresh();
    setPhase("ready");
    void sync();
  };

  // ---- a scan: decided and shown at once, then stored
  const handle = useCallback(
    async (raw: string, fromCamera = false) => {
      const d = data.current;
      if (!d || showing.current) return; // detection pauses while a result shows
      const text = raw.trim();
      if (!text) return;
      const nowMs = Date.now();
      if (lastCode.current && lastCode.current.code === text && nowMs - lastCode.current.at < 2500) return;
      lastCode.current = { code: text, at: nowMs };
      const r = await checkScan(text, d.state, nowMs);
      // The same holder still in front of the camera: no second result (review D-e). A code typed
      // or a picture chosen by staff is a deliberate check and always shows its result.
      if (fromCamera && !r.ok && r.reason === "already" && r.token && nowMs - (lastAdmit.current.get(r.token.ticketId) ?? 0) < REPEAT_QUIET_MS) return;
      const at = correctedNow(d.state, nowMs);
      showing.current = true;
      setResult({ ...r, at });
      beep(r.ok);
      window.setTimeout(() => {
        showing.current = false;
        setResult((cur) => (cur && cur.at === at ? null : cur));
      }, RESULT_MS);
      const line: LogLine = { at, ok: r.ok, reason: r.ok ? "valid" : r.reason, product: r.ok ? r.product : undefined, name: r.ok ? r.name : undefined, day: r.ok ? r.day : r.day, entry: !r.ok ? r.entry : undefined };
      d.log = [...d.log.slice(-49), line];
      if (r.ok) {
        const entry = { at, gate: d.device.gate, device: d.device.deviceId };
        admit(d.state, r.token.ticketId, entry);
        lastAdmit.current.set(r.token.ticketId, nowMs);
        const pending = { id: crypto.randomUUID(), ticketId: r.token.ticketId, generation: r.token.generation, scannedAt: new Date(at).toISOString() };
        d.pending.push(pending);
        await recordScan(eventId, line, { ticketId: r.token.ticketId, entry, pending }).catch(() => undefined);
      } else {
        d.refused[r.reason] = (d.refused[r.reason] ?? 0) + 1;
        await recordScan(eventId, line).catch(() => undefined);
        void saveMeta(d).catch(() => undefined);
      }
      refresh();
      if (r.ok && navigator.onLine) void sync();
    },
    [eventId, sync],
  );

  // ---- the camera and pictures: BarcodeDetector where present, else jsQR (review D-e)
  const decode = useCallback(
    async (src: CanvasImageSource, w: number, h: number): Promise<string | null> => {
      if (hasDetector) {
        try {
          const det = new (window as unknown as { BarcodeDetector: new (o: { formats: string[] }) => Detector }).BarcodeDetector({ formats: ["qr_code"] });
          const found = await det.detect(src as ImageBitmap);
          if (found[0]?.rawValue) return found[0].rawValue;
        } catch {
          // fall through to jsQR
        }
      }
      const img = pixels(src, w, h);
      if (!img) return null;
      const jsQR = ((await import("jsqr")) as unknown as { default: JsQR }).default;
      return jsQR(img.data, img.width, img.height, { inversionAttempts: "dontInvert" })?.data ?? null;
    },
    [hasDetector],
  );
  const stopCamera = () => {
    streamRef.current?.getTracks().forEach((tr) => tr.stop());
    streamRef.current = null;
    setCamera(false);
  };
  const startCamera = async () => {
    try {
      if (!navigator.mediaDevices?.getUserMedia) throw new Error("no camera");
      const stream = await navigator.mediaDevices.getUserMedia({ video: { facingMode: "environment" } });
      streamRef.current = stream;
      setCamera(true);
      const loop = async () => {
        const v = videoRef.current;
        if (!streamRef.current || !v) return;
        if (!showing.current && v.readyState >= 2) {
          try {
            const text = await decode(v, v.videoWidth, v.videoHeight);
            if (text) await handle(text, true);
          } catch {
            // a frame that could not be read
          }
        }
        window.setTimeout(() => void loop(), 250);
      };
      window.setTimeout(() => {
        if (videoRef.current) {
          videoRef.current.srcObject = stream;
          void videoRef.current.play().catch(() => undefined);
        }
        void loop();
      }, 50);
    } catch {
      setError(t("noCamera"));
    }
  };
  useEffect(() => () => streamRef.current?.getTracks().forEach((tr) => tr.stop()), []);
  const scanImage = async (file: File | undefined) => {
    if (!file) return;
    try {
      const bmp = await createImageBitmap(file);
      const text = await decode(bmp, bmp.width, bmp.height);
      if (text) await handle(text);
      else setResult({ ok: false, reason: "invalid", at: Date.now() });
    } catch {
      setResult({ ok: false, reason: "invalid", at: Date.now() });
    }
  };

  const d = view;
  const tz = d?.state.tz ?? "Europe/Bucharest";
  const age = d ? syncAge(d.state, now) : null;
  const reasonText = (r: { ok: boolean; reason?: string; entry?: { at: number; gate: string }; day?: string | null }) =>
    r.ok
      ? t("valid")
      : r.reason === "already" && r.entry
        ? t("reason_already", { time: fmtClock(r.entry.at, locale, tz), gate: r.entry.gate || "—" })
        : r.reason === "already"
          ? t("reason_already_short")
          : r.reason === "wrong_day"
            ? t("reason_wrong_day", { day: fmtDay(r.day ?? "", locale) })
            : t(`reason_${r.reason ?? "invalid"}` as "reason_invalid");
  const productName = (id?: string) => (id && d?.state.products[id] ? d.state.products[id][locale] || d.state.products[id].en : "");

  if (phase === "denied" || phase === "closed" || phase === "revoked") {
    return (
      <p role="alert" data-testid="door-denied" data-reason={phase}>
        {phase === "closed" ? t("closed") : phase === "revoked" ? t("revoked") : t("denied")}
      </p>
    );
  }
  return (
    <div className="space-y-4" data-testid="door" data-phase={phase} data-device-id={d?.device.deviceId}>
      {d && (
        <header className={`space-y-1 rounded-xl border p-3 text-sm ${age?.stale ? "border-amber-500 bg-amber-100 text-amber-950" : ""}`} data-testid="door-header" data-stale={age?.stale ? "true" : "false"}>
          <p className="font-semibold break-words">
            {(d.state.products["__event"]?.[locale] ?? "") || t("title")} · {t("gate")}: {d.device.gate}
          </p>
          <p data-testid="door-sync-age">
            {online ? t("online") : t("offline")} · {age?.minutes === 0 ? t("lastSyncNow") : age?.minutes !== null && age?.minutes !== undefined ? t("lastSync", { minutes: age.minutes }) : ""}
          </p>
          {age?.neverClock && <p data-testid="door-no-clock">{t("neverClock")}</p>}
          {d.pending.length > 0 && <p data-testid="door-pending">{t("pending", { n: d.pending.length })}</p>}
        </header>
      )}

      {(phase === "unprepared" || phase === "preparing") && (
        <div className="space-y-3 rounded-xl border p-4">
          <p className="font-semibold">{t("notPrepared")}</p>
          <p className="text-sm">{t("prepareLead")}</p>
          <label className="grid gap-1 text-sm">
            {t("gate")}
            <input className="w-full rounded-md border bg-background px-2 py-2" value={gate} onChange={(e) => setGate(e.target.value)} maxLength={40} data-testid="door-gate" />
          </label>
          <button type="button" className="w-full rounded-md bg-foreground px-3 py-3 font-semibold text-background disabled:opacity-50" disabled={phase === "preparing" || !gate.trim()} onClick={() => void prepare()} data-testid="door-prepare">
            {phase === "preparing" ? t("preparing", { done: progress }) : t("prepare")}
          </button>
        </div>
      )}

      {error && (
        <p role="alert" className="text-sm" data-testid="door-error">
          {error}
        </p>
      )}

      {phase === "ready" && d && (
        <div className="space-y-3">
          <p className="text-lg font-bold" data-testid="door-ready">
            {t("ready")}
          </p>
          <div className="space-y-2">
            {camera ? (
              <>
                <video ref={videoRef} className="aspect-square w-full rounded-xl bg-black object-cover" muted playsInline />
                <button type="button" className="w-full rounded-md border px-3 py-2 font-semibold" onClick={stopCamera}>
                  {t("stopCamera")}
                </button>
              </>
            ) : (
              <button type="button" className="w-full rounded-md bg-foreground px-3 py-3 font-semibold text-background" onClick={() => void startCamera()} data-testid="door-camera">
                {t("scanCamera")}
              </button>
            )}
            <label className="block w-full cursor-pointer rounded-md border px-3 py-2 text-center text-sm font-semibold">
              {t("scanImage")}
              <input type="file" accept="image/*" capture="environment" className="sr-only" onChange={(e) => void scanImage(e.target.files?.[0])} data-testid="door-image" />
            </label>
          </div>
          <form
            className="flex gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              void handle(code);
              setCode("");
            }}
          >
            <label className="sr-only" htmlFor="door-code">
              {t("enterCode")}
            </label>
            <input id="door-code" className="min-w-0 flex-1 rounded-md border bg-background px-2 py-2 font-mono text-xs" value={code} onChange={(e) => setCode(e.target.value)} placeholder={t("enterCode")} autoComplete="off" data-testid="door-code-input" />
            <button type="submit" className="shrink-0 rounded-md bg-foreground px-3 py-2 text-sm font-semibold text-background" data-testid="door-check">
              {t("check")}
            </button>
          </form>
          <div className="flex flex-wrap gap-2 text-sm">
            <button type="button" className="rounded-md border px-3 py-1.5" disabled={!online} onClick={() => void sync()} data-testid="door-sync">
              {t("sync")}
            </button>
            <button type="button" className="rounded-md border px-3 py-1.5" onClick={() => void wipe("unprepared")} data-testid="door-forget">
              {t("reset")}
            </button>
          </div>
          {d.state.conflicts.length > 0 && (
            <div className="space-y-1" data-testid="door-conflicts">
              <p className="font-semibold">{t("conflicts")}</p>
              <ul className="space-y-1 text-sm">
                {d.state.conflicts.slice(-10).reverse().map((c, i) => (
                  <li key={i}>{t("conflict", { first: fmtClock(c.first.at, locale, tz), firstGate: c.first.gate, dup: fmtClock(c.dup.at, locale, tz), dupGate: c.dup.gate })}</li>
                ))}
              </ul>
            </div>
          )}
          <div className="space-y-1">
            <p className="font-semibold">{t("log")}</p>
            <ul className="space-y-1 text-sm" data-testid="door-log">
              {d.log.slice(-10).reverse().map((l, i) => (
                <li key={i} className={l.ok ? "text-green-800" : "text-red-800"}>
                  {fmtClock(l.at, locale, tz)} · {reasonText(l)}
                  {l.product ? ` · ${productName(l.product)}` : ""}
                </li>
              ))}
            </ul>
          </div>
        </div>
      )}

      {result && (
        <button
          type="button"
          className={`fixed inset-0 z-50 flex flex-col items-center justify-center gap-3 p-6 text-center ${result.ok ? "bg-green-600" : "bg-red-600"} text-white`}
          onClick={() => {
            showing.current = false;
            setResult(null);
          }}
          data-testid="door-result"
          data-ok={result.ok ? "true" : "false"}
          data-reason={result.ok ? "valid" : result.reason}
        >
          <span className="text-4xl font-black">{result.ok ? "✓" : "✕"}</span>
          <span className="text-2xl font-bold break-words" data-testid="door-result-text">
            {reasonText(result)}
          </span>
          {result.ok && (
            <span className="text-lg break-words">
              {productName(result.product)}
              {result.name ? ` · ${result.name}` : ""}
              {result.day ? ` · ${fmtDay(result.day, locale)}` : ""}
            </span>
          )}
        </button>
      )}
    </div>
  );
}
