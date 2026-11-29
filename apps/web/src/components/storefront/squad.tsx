"use client";
// Squad buy (step 8, F1): the leader starts a squad (one group hold), pays their own share on the
// normal checkout, then shares a link per seat; each friend opens their link on their own phone,
// pays their share (or first instalment) on the normal checkout, and holds and names their own
// ticket. One static page; the island reads the address (?start=…, ?id=<squad>, ?join=<token>) and
// asks the core through our own origin every 3 seconds while the squad can still change.
import { useCallback, useEffect, useRef, useState } from "react";
import type { components } from "@/lib/core/schema";
import type { Currency } from "@/lib/pricing";
import { fill, type ShopLabels } from "@/lib/storefront/labels";
import type { Locale } from "@/lib/storefront/schema";
import { money } from "./all-in-price";
import { messageFor } from "./checkout";
import { clearPass, passHeaders } from "./queue-client";
import { newKey, shopApi, type Problem } from "./shop-api";

type SquadView = components["schemas"]["SquadView"];
type SquadSeat = components["schemas"]["SquadSeat"];
type Created = components["schemas"]["SquadCreated"];
type Joined = components["schemas"]["SquadJoined"];
type L10n = { ro: string; en: string };
type EventNames = Record<string, { name: L10n; products: Record<string, L10n>; squadWindow?: number }>;
type Props = { labels: ShopLabels; locale: Locale; base: string; events: EventNames };

const btn = "inline-flex min-h-11 items-center justify-center rounded-[var(--eps-radius)] px-5 py-2 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-50";
const primary = `${btn} bg-[var(--eps-primary)] text-[var(--eps-on-primary)]`;
const secondary = `${btn} border-2 border-[var(--eps-primary)] text-[var(--eps-primary)]`;
const box = "rounded-[var(--eps-radius)] border border-[color-mix(in_srgb,var(--eps-on-surface)_15%,transparent)] bg-[color-mix(in_srgb,var(--eps-on-surface)_4%,var(--eps-surface))] p-4";
const input = "min-h-11 w-full rounded-[var(--eps-radius)] border border-[color-mix(in_srgb,var(--eps-on-surface)_30%,transparent)] bg-[var(--eps-surface)] px-3 py-2";
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const TOKEN = /^[A-Za-z0-9_-]{22}$/;
const LINK_KEY = "eps-squad-link";

const tx = (v: L10n | undefined, l: Locale) => (v ? (v[l] || v[l === "ro" ? "en" : "ro"] || "").trim() : "");

function windowText(minutes: number, labels: ShopLabels): string {
  if (minutes % 60 === 0) return fill(minutes === 60 ? labels.squadHour : labels.squadHours, { n: minutes / 60 });
  return fill(labels.squadMinutes, { n: minutes });
}

function clock(s: number): string {
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = String(s % 60).padStart(2, "0");
  return h > 0 ? `${h}:${String(m).padStart(2, "0")}:${sec}` : `${m}:${sec}`;
}

/** Seconds left until the squad's deadline, from the server's clock (not the page's). */
function useLeft(deadline: string | undefined, skew: number): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 500);
    return () => clearInterval(t);
  }, []);
  if (!deadline) return 0;
  return Math.max(0, Math.floor((Date.parse(deadline) - (now + skew)) / 1000));
}

function ProblemBox({ labels, problem, testId = "squad-error" }: { labels: ShopLabels; problem: Problem; testId?: string }) {
  const left = (problem.data as { left?: number } | undefined)?.left;
  return (
    <div role="alert" className={`${box} border-[var(--eps-primary)]`} data-testid={testId} data-code={problem.code}>
      <p className="font-semibold">{messageFor(labels, problem)}</p>
      {problem.code === "EPS-CAP-REACHED" && typeof left === "number" && left > 0 && <p>{fill(labels.err_cap_left, { n: left })}</p>}
      {problem.code.startsWith("EPS-") && (
        <p className="text-sm">
          {labels.errorCode}: <code data-testid="error-code">{problem.code}</code>
        </p>
      )}
    </div>
  );
}

/** Keeps the address on the language links (the squad or the link is in the query). */
function keepQueryOnLanguageLinks() {
  for (const a of document.querySelectorAll<HTMLAnchorElement>('a[data-testid^="shop-lang-"]')) {
    a.href = `${a.href.split("?")[0]}${window.location.search}`;
  }
}

type Mode = { kind: "start"; event: string; v: number; product: string; size: number; instance?: string } | { kind: "squad"; id: string } | { kind: "join"; token: string } | { kind: "bad" };

function modeOf(sp: URLSearchParams): Mode {
  const id = sp.get("id");
  if (id && UUID.test(id)) return { kind: "squad", id };
  const token = sp.get("join");
  if (token && TOKEN.test(token)) {
    // The link's token leaves the address once read (step 8 review sec L2); a reload or a language
    // switch in this tab finds it again.
    try {
      sessionStorage.setItem(LINK_KEY, token);
      window.history.replaceState(null, "", `${window.location.pathname}?invite=1`);
    } catch {}
    return { kind: "join", token };
  }
  if (sp.get("invite") === "1") {
    let saved: string | null = null;
    try {
      saved = sessionStorage.getItem(LINK_KEY);
    } catch {}
    if (saved && TOKEN.test(saved)) return { kind: "join", token: saved };
  }
  const event = sp.get("event") ?? "";
  const product = sp.get("product") ?? "";
  const v = Number(sp.get("v"));
  const size = Number(sp.get("size"));
  const instance = sp.get("instance") ?? undefined;
  if (sp.get("start") === "1" && UUID.test(event) && UUID.test(product) && Number.isInteger(v) && v >= 1 && Number.isInteger(size) && size >= 2 && size <= 10) {
    if (instance && !/^\d{4}-\d{2}-\d{2}(T\d{2}:\d{2})?$/.test(instance)) return { kind: "bad" };
    return { kind: "start", event, v, product, size, instance };
  }
  return { kind: "bad" };
}

export function Squad({ labels, locale, base, events }: Props) {
  const [mode, setMode] = useState<Mode | null>(null);
  useEffect(() => {
    queueMicrotask(() => {
      setMode(modeOf(new URLSearchParams(window.location.search)));
      keepQueryOnLanguageLinks();
    });
  }, []);
  return (
    <div className="mx-auto max-w-3xl space-y-4 px-4 py-8" data-testid="squad-page" data-ready={mode ? "1" : undefined}>
      <h1 className="font-[family-name:var(--eps-font-heading)] text-3xl font-bold">{labels.squadTitle}</h1>
      <p className="text-sm" role="note" data-testid="simulated-payments">
        {labels.simulatedPayments}
      </p>
      {!mode && <p role="status">{labels.squadLoading}</p>}
      {mode?.kind === "bad" && (
        <div className="space-y-3">
          <p className="text-xl font-semibold" data-testid="squad-not-found">
            {labels.squadNotFound}
          </p>
          <a href={base} className="text-sm font-semibold underline">
            {labels.backToShop}
          </a>
        </div>
      )}
      {mode?.kind === "start" && <Start mode={mode} labels={labels} locale={locale} base={base} events={events} />}
      {mode?.kind === "squad" && <Board id={mode.id} labels={labels} locale={locale} base={base} />}
      {mode?.kind === "join" && <Invite token={mode.token} labels={labels} locale={locale} base={base} />}
    </div>
  );
}

// -------------------------------------------------------------------------------- start a squad

function Start({ mode, labels, locale, base, events }: { mode: Extract<Mode, { kind: "start" }>; labels: ShopLabels; locale: Locale; base: string; events: EventNames }) {
  const [size, setSize] = useState(mode.size);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem | null>(null);
  const nameRef = useRef<HTMLInputElement>(null);
  const ev = events[mode.event];
  const start = async (n: number) => {
    const name = (nameRef.current?.value ?? "").trim();
    if (!name) {
      nameRef.current?.focus();
      return;
    }
    setBusy(true);
    setProblem(null);
    // One key per hand-off and size: a reload or a double click starts one squad.
    const handoff = `eps-squad:${mode.event}:${mode.v}:${mode.product}:${mode.instance ?? ""}:${n}`;
    let key = newKey();
    try {
      key = sessionStorage.getItem(handoff) ?? key;
      sessionStorage.setItem(handoff, key);
    } catch {}
    const body = { eventId: mode.event, version: mode.v, productId: mode.product, size: n, leaderName: name, locale, ...(mode.instance ? { instance: mode.instance } : {}) };
    const r = await shopApi<Created>("squads", { method: "POST", key, body, headers: passHeaders(mode.event) });
    if (!r.ok) {
      try {
        sessionStorage.removeItem(handoff);
      } catch {}
      const sale = (r.problem.data as { saleId?: string } | undefined)?.saleId;
      if (r.problem.code === "EPS-PASS-REQUIRED" && sale && UUID.test(sale)) {
        clearPass(mode.event);
        const back = `${window.location.pathname}${window.location.search}`;
        // eslint-disable-next-line @next/next/no-location-assign-relative-destination
        window.location.assign(`${base}/queue?sale=${sale}&next=${encodeURIComponent(back)}`);
        return;
      }
      setProblem(r.problem);
      setBusy(false);
      return;
    }
    // The leader pays their own share first, on the normal checkout.
    // eslint-disable-next-line @next/next/no-location-assign-relative-destination
    window.location.assign(`${base}/checkout?order=${r.data.leaderOrderId}`);
  };
  const left = (problem?.data as { left?: number } | undefined)?.left;
  const openOrder = (problem?.data as { orderId?: string } | undefined)?.orderId;
  return (
    <div className="space-y-4" data-testid="squad-start">
      <div className={box}>
        <p className="text-xl font-semibold" data-testid="squad-start-title">
          {fill(labels.squadStartTitle, { n: size })}
        </p>
        {ev && (
          <p className="mt-1" data-testid="squad-start-product">
            {tx(ev.name, locale)} · {tx(ev.products[mode.product], locale)}
          </p>
        )}
        <p className="mt-2 text-sm">{fill(labels.squadStartLead, { n: size })}</p>
        <p className="mt-2 text-sm" data-testid="squad-start-rules">
          {fill(labels.squadStartRules, { time: windowText(ev?.squadWindow ?? 30, labels) })}
        </p>
      </div>
      <form
        className="space-y-3"
        onSubmit={(e) => {
          e.preventDefault();
          void start(size);
        }}
      >
        <label className="block space-y-1">
          <span className="text-sm font-semibold">{labels.squadYourName}</span>
          <input ref={nameRef} name="leaderName" className={input} maxLength={40} autoComplete="given-name" required data-testid="squad-leader-name" />
          <span className="block text-xs">{labels.squadYourNameHint}</span>
        </label>
        <button type="submit" className={primary} disabled={busy} data-testid="squad-start-button">
          {busy ? labels.squadStarting : fill(labels.squadStart, { n: size })}
        </button>
      </form>
      {problem && <ProblemBox labels={labels} problem={problem} />}
      {problem?.code === "EPS-SQUAD-SHORT" && typeof left === "number" && left >= 2 && (
        <div className="space-y-2" data-testid="squad-short">
          <p>{fill(labels.squadShortLeft, { n: left })}</p>
          <button
            type="button"
            className={secondary}
            onClick={() => {
              setSize(left);
              void start(left);
            }}
            data-testid="squad-start-smaller"
          >
            {fill(labels.squadStartSmaller, { n: left })}
          </button>
        </div>
      )}
      {problem?.code === "EPS-SQUAD-ORDER-OPEN" && openOrder && UUID.test(openOrder) && (
        <a href={`${base}/checkout?order=${openOrder}`} className={secondary} data-testid="squad-open-order">
          {labels.squadOpenOrderLink}
        </a>
      )}
      <a href={base} className="block text-sm font-semibold underline">
        {labels.backToShop}
      </a>
    </div>
  );
}

// -------------------------------------------------------------------------------- shared parts

/** How often a squad page asks the core (review D-f): every 3 s while the squad can change; every
 * 12 s once the caller's own seat is settled; never while the tab is hidden or the squad ended. A
 * poll sends the version it holds and an unchanged squad answers 304 with nothing to send. */
export function pollDelay(view: SquadView | null, hidden: boolean): number | null {
  if (hidden) return null;
  if (!view) return 3000;
  // A covered ticket can still be asked for, given and claimed after the squad ended.
  const claims = view.role === "leader" ? view.seats.some((x) => x.status === "covered") : !!view.seat && (view.seat.claimPending || view.seat.status === "covered");
  if (view.state !== "forming" && view.state !== "active") return claims ? 3000 : null;
  const mine = view.seat ? view.seat.mine && (view.seat.status === "paid" || view.seat.status === "claimed") : view.role === "member" && view.seats.some((x) => x.you && x.status === "paid");
  return mine ? 12_000 : 3000;
}

function useSquad(path: string) {
  const [view, setView] = useState<SquadView | null>(null);
  const [problem, setProblem] = useState<Problem | null>(null);
  const [skew, setSkew] = useState(0);
  const [hidden, setHidden] = useState(false);
  const version = useRef<string | null>(null);
  const load = useCallback(
    async (fresh = false) => {
      const v = !fresh && version.current ? `?v=${encodeURIComponent(version.current)}` : "";
      const r = await shopApi<SquadView>(`${path}${v}`);
      if (r.status === 304) return;
      if (r.ok) {
        version.current = r.data.version;
        setView(r.data);
        setSkew(Date.parse(r.data.serverTime) - Date.now());
        setProblem(null);
      } else if (r.status !== 0) setProblem(r.problem);
    },
    [path],
  );
  const every = pollDelay(view, hidden);
  useEffect(() => {
    const onVis = () => setHidden(document.visibilityState === "hidden");
    document.addEventListener("visibilitychange", onVis);
    return () => document.removeEventListener("visibilitychange", onVis);
  }, []);
  useEffect(() => {
    queueMicrotask(() => void load(true));
  }, [load]);
  useEffect(() => {
    if (!every) return;
    const t = setInterval(() => void load(), every);
    const onFocus = () => void load();
    window.addEventListener("focus", onFocus);
    return () => {
      clearInterval(t);
      window.removeEventListener("focus", onFocus);
    };
  }, [load, every]);
  const reload = useCallback(() => load(true), [load]);
  return { view, setView, problem, skew, load: reload };
}

function Summary({ view, labels, locale, skew }: { view: SquadView; labels: ShopLabels; locale: Locale; skew: number }) {
  const left = useLeft(view.deadline, skew);
  const cur = view.currency as Currency;
  const live = view.state === "forming" || view.state === "active";
  return (
    <div className={box} data-testid="squad-summary" data-state={view.state} data-paid={view.paid} data-size={view.size}>
      <p className="font-semibold" data-testid="squad-event">
        {tx(view.eventName, locale)}
      </p>
      <p className="text-sm">
        {view.size} × {tx(view.productName, locale)}
        {view.instance ? ` · ${view.instance.replace("T", " ")}` : ""}
      </p>
      <p className="mt-2 text-lg font-bold" data-testid="squad-share-price">
        {fill(labels.squadSharePrice, { price: money(view.unitAllInMinor, cur, locale) })}
      </p>
      <p className="text-xs">{labels.squadSharePriceNote}</p>
      <div className="mt-3 flex flex-wrap items-center gap-x-6 gap-y-1">
        <p className="text-lg font-semibold" data-testid="squad-progress">
          {fill(labels.squadProgress, { paid: view.paid, size: view.size })}
        </p>
        <p data-testid="squad-state">
          {view.state === "forming" && view.role !== "leader"
            ? fill(labels.squadState_forming_friend, { leader: view.leaderName })
            : ((labels[`squadState_${view.state}` as keyof ShopLabels] as string) ?? view.state)}
        </p>
        {/* A forming squad's clock is the leader's checkout: friends do not see it (review D-e). */}
        {live && (view.state === "active" || view.role === "leader") && (
          <p role="timer" data-testid="squad-timer" data-seconds={left}>
            {fill(labels.squadTimeLeft, { time: clock(left) })}
          </p>
        )}
      </div>
      <progress className="mt-2 h-2 w-full" max={view.size} value={view.paid} aria-label={fill(labels.squadProgress, { paid: view.paid, size: view.size })} />
    </div>
  );
}

function CopyLink({ url, labels, testId, shareText }: { url: string; labels: ShopLabels; testId: string; shareText: string }) {
  const [done, setDone] = useState(false);
  const canShare = typeof navigator !== "undefined" && typeof navigator.share === "function";
  return (
    <div className="flex flex-wrap items-center gap-2">
      <input readOnly value={url} className={`${input} min-w-0 flex-1 text-xs`} data-testid={testId} aria-label={testId} onFocus={(e) => e.currentTarget.select()} />
      <button
        type="button"
        className={secondary}
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(url);
            setDone(true);
          } catch {
            setDone(false);
          }
        }}
      >
        {done ? labels.copied : labels.copy}
      </button>
      {canShare && (
        <button
          type="button"
          className={secondary}
          onClick={() => {
            navigator.share({ text: shareText, url }).catch(() => {});
          }}
        >
          {labels.squadShare}
        </button>
      )}
    </div>
  );
}

/** A seat's status in words, for the viewer (review D-e): the leader's own seat and cover, and why
 * a released seat was released. */
function seatLabel(s: SquadSeat, view: SquadView, labels: ShopLabels): string {
  if (s.no === 1 && (s.status === "paid" || s.status === "open" || s.status === "paying")) {
    return view.role === "leader" ? (s.status === "paid" ? labels.seat_yours_paid : labels.seat_yours_unpaid) : s.status === "paid" ? labels.seat_paid : fill(labels.seat_leader_unpaid, { leader: view.leaderName });
  }
  if (s.status === "released") {
    return s.releasedBy === "leader" ? labels.seat_released_leader : s.releasedBy === "squad" ? labels.seat_released_squad : labels.seat_released_deadline;
  }
  return (labels[`seat_${s.status}` as keyof ShopLabels] as string) ?? s.status;
}

// -------------------------------------------------------------------------------- the leader's (and members') page

function Board({ id, labels, locale, base }: { id: string; labels: ShopLabels; locale: Locale; base: string }) {
  const { view, setView, problem, skew, load } = useSquad(`squads/${id}`);
  const [action, setAction] = useState<Problem | null>(null);
  const [busy, setBusy] = useState(false);
  if (!view) {
    return problem ? (
      <div className="space-y-3">
        {problem.code === "EPS-SQUAD-NOT-FOUND" || problem.status === 404 ? (
          <p className="text-xl font-semibold" data-testid="squad-not-found">
            {labels.squadNotFound}
          </p>
        ) : (
          <ProblemBox labels={labels} problem={problem} />
        )}
      </div>
    ) : (
      <p role="status">{labels.squadLoading}</p>
    );
  }
  const leader = view.role === "leader";
  const act = async (seat: number, what: "link" | "release" | "cover" | "give") => {
    setBusy(true);
    setAction(null);
    if (what === "cover") {
      const r = await shopApi<Joined>(`squads/${id}/seats/${seat}/cover`, { method: "POST" });
      if (r.ok) {
        // eslint-disable-next-line @next/next/no-location-assign-relative-destination
        window.location.assign(`${base}/checkout?order=${r.data.orderId}`);
        return;
      }
      setAction(r.problem);
    } else {
      const r = await shopApi<SquadView>(`squads/${id}/seats/${seat}/${what}`, { method: "POST" });
      if (r.ok) setView(r.data);
      else setAction(r.problem);
    }
    setBusy(false);
    void load();
  };
  const origin = typeof window !== "undefined" ? window.location.origin : "";
  const linkOf = (s: SquadSeat) => (s.link ? `${origin}${base}/squad?join=${s.link}` : "");
  const shareText = fill(labels.squadShareText, { event: tx(view.eventName, locale) });
  const live = view.state === "forming" || view.state === "active";
  return (
    <div className="space-y-4" data-testid="squad-board" data-role={view.role}>
      <Summary view={view} labels={labels} locale={locale} skew={skew} />
      {leader && view.state === "forming" && view.leaderOrderId && (
        <div className={`${box} space-y-2`} data-testid="squad-forming">
          <p className="font-semibold">{labels.squadFormingLead}</p>
          <a href={`${base}/checkout?order=${view.leaderOrderId}`} className={primary} data-testid="squad-pay-share">
            {labels.squadPayShare}
          </a>
        </div>
      )}
      {leader && view.state === "active" && <p className="text-sm">{labels.squadLeaderLead}</p>}
      {!leader && <p data-testid="squad-member-lead">{fill(labels.squadMemberLead, { leader: view.leaderName })}</p>}
      {!live && <p className="font-semibold" data-testid="squad-ended">{labels.squadEndedLead}</p>}
      <ul className="space-y-3" data-testid="squad-seats">
        {view.seats.map((s) => {
          const url = linkOf(s);
          const canManage = leader && live && s.no > 1 && (s.status === "open" || s.status === "joined");
          return (
            <li key={s.no} className={`${box} min-w-0 space-y-2`} data-testid="squad-seat" data-seat={s.no} data-status={s.status}>
              <div className="flex flex-wrap items-baseline justify-between gap-2">
                <p className="font-semibold">
                  {fill(labels.squadSeat, { n: s.no })}
                  {s.no === 1 && leader ? ` · ${labels.squadYou}` : s.displayName ? ` · ${s.displayName}` : s.you ? ` · ${labels.squadYou}` : ""}
                </p>
                <p className="text-sm" data-testid="squad-seat-status">
                  {seatLabel(s, view, labels)}
                </p>
              </div>
              {leader && s.status === "covering" && s.orderId && (
                <div className="space-y-1" data-testid={`squad-covering-${s.no}`}>
                  <p className="text-sm">{labels.squadCoverLead}</p>
                  <a href={`${base}/checkout?order=${s.orderId}`} className={primary} data-testid={`squad-continue-cover-${s.no}`}>
                    {labels.squadContinuePay}
                  </a>
                </div>
              )}
              {leader && s.status === "covered" && s.claimRequest && (
                <div className="space-y-1" data-testid={`squad-claim-request-${s.no}`}>
                  <p className="text-sm font-semibold">{fill(labels.squadClaimRequest, { name: s.claimRequest })}</p>
                  <button type="button" className={primary} disabled={busy} onClick={() => void act(s.no, "give")} data-testid={`squad-give-${s.no}`}>
                    {fill(labels.squadGive, { name: s.claimRequest })}
                  </button>
                </div>
              )}
              {leader && url && view.state === "active" && s.status !== "covered" && <CopyLink url={url} labels={labels} testId={`squad-link-${s.no}`} shareText={shareText} />}
              {leader && url && view.state === "forming" && <CopyLink url={url} labels={labels} testId={`squad-link-${s.no}`} shareText={shareText} />}
              {leader && url && s.status === "covered" && (
                <div className="space-y-1">
                  <p className="text-sm">{labels.squadClaimLinkLead}</p>
                  <CopyLink url={url} labels={labels} testId={`squad-link-${s.no}`} shareText={shareText} />
                  <button type="button" className={secondary} disabled={busy} onClick={() => void act(s.no, "link")} data-testid={`squad-replace-${s.no}`}>
                    {labels.squadReplaceLink}
                  </button>
                </div>
              )}
              {canManage && (
                <div className="flex flex-wrap gap-2">
                  <button type="button" className={secondary} disabled={busy} onClick={() => void act(s.no, "link")} data-testid={`squad-replace-${s.no}`}>
                    {labels.squadReplaceLink}
                  </button>
                  <button
                    type="button"
                    className={secondary}
                    disabled={busy}
                    onClick={() => {
                      if (window.confirm(fill(labels.squadReleaseConfirm, { n: s.no }))) void act(s.no, "release");
                    }}
                    data-testid={`squad-release-${s.no}`}
                  >
                    {labels.squadRelease}
                  </button>
                  {view.state === "active" && s.status === "open" && (
                    <div className="w-full space-y-1">
                      <button type="button" className={secondary} disabled={busy} onClick={() => void act(s.no, "cover")} data-testid={`squad-cover-${s.no}`}>
                        {labels.squadCover}
                      </button>
                      <p className="text-xs">{labels.squadCoverLead}</p>
                    </div>
                  )}
                </div>
              )}
            </li>
          );
        })}
      </ul>
      {action && <ProblemBox labels={labels} problem={action} />}
      <a href={base} className="block text-sm font-semibold underline">
        {labels.backToShop}
      </a>
    </div>
  );
}

// -------------------------------------------------------------------------------- a friend's link

function Invite({ token, labels, locale, base }: { token: string; labels: ShopLabels; locale: Locale; base: string }) {
  const { view, problem, skew, load } = useSquad(`squad-links/${token}`);
  const [action, setAction] = useState<Problem | null>(null);
  const [busy, setBusy] = useState(false);
  const nameRef = useRef<HTMLInputElement>(null);
  const claimName = useRef<HTMLInputElement>(null);
  if (!view) {
    return problem ? (
      <div className="space-y-3">
        {problem.code === "EPS-SQUAD-NOT-FOUND" || problem.status === 404 ? (
          <p className="text-xl font-semibold" data-testid="squad-not-found">
            {labels.squadNotFound}
          </p>
        ) : (
          <ProblemBox labels={labels} problem={problem} />
        )}
        <a href={base} className="text-sm font-semibold underline">
          {labels.backToShop}
        </a>
      </div>
    ) : (
      <p role="status">{labels.squadLoading}</p>
    );
  }
  const seat = view.seat!;
  const join = async (again = false) => {
    const name = (nameRef.current?.value ?? "").trim();
    if (!name && !again) {
      nameRef.current?.focus();
      return;
    }
    setBusy(true);
    setAction(null);
    const r = await shopApi<Joined>(`squad-links/${token}/join`, { method: "POST", body: name ? { displayName: name } : {} });
    if (r.ok) {
      // eslint-disable-next-line @next/next/no-location-assign-relative-destination
      window.location.assign(`${base}/checkout?order=${r.data.orderId}`);
      return;
    }
    setAction(r.problem);
    setBusy(false);
    void load();
  };
  const claim = async () => {
    setBusy(true);
    setAction(null);
    const displayName = (claimName.current?.value ?? "").trim();
    const r = await shopApi<{ squad: SquadView; pending: boolean }>(`squad-links/${token}/claim`, { method: "POST", body: displayName ? { displayName } : {} });
    if (!r.ok && (r.problem.code === "EPS-SIGN-IN-REQUIRED" || r.status === 401)) {
      // eslint-disable-next-line @next/next/no-location-assign-relative-destination
      window.location.assign(`/sign-in?next=${encodeURIComponent(window.location.pathname + window.location.search)}`);
      return;
    }
    if (!r.ok) setAction(r.problem);
    setBusy(false);
    void load();
  };
  const order = seat.orderId ? `${base}/checkout?order=${seat.orderId}` : null;
  return (
    <div className="space-y-4" data-testid="squad-invite" data-seat-status={seat.status} data-mine={seat.mine ? "1" : "0"}>
      <p className="text-xl font-semibold" data-testid="squad-invite-title">
        {fill(labels.squadInvite, { leader: view.leaderName })}
      </p>
      <Summary view={view} labels={labels} locale={locale} skew={skew} />
      {seat.leader && (
        <div className={`${box} space-y-2`} data-testid="squad-leader-link">
          <p>{labels.squadLeaderLink}</p>
          <a href={`${base}/squad?id=${view.id}`} className={secondary}>
            {labels.squadOpenSquad}
          </a>
        </div>
      )}
      {!seat.leader && view.state === "forming" && <p data-testid="squad-forming-friend">{fill(labels.squadFormingFriend, { leader: view.leaderName })}</p>}
      {!seat.leader && (view.state === "forming" || view.state === "active") && (
        <p className="text-sm" data-testid="squad-deadline-rule">
          {labels.squadDeadlineRule}
        </p>
      )}
      {seat.canJoin && !seat.mine && (
        <form
          className="space-y-3"
          onSubmit={(e) => {
            e.preventDefault();
            void join();
          }}
          data-testid="squad-join-form"
        >
          <label className="block space-y-1">
            <span className="text-sm font-semibold">{labels.squadJoinName}</span>
            <input ref={nameRef} name="displayName" className={input} maxLength={40} autoComplete="given-name" required data-testid="squad-join-name" />
            <span className="block text-xs">{fill(labels.squadJoinNameHint, { leader: view.leaderName })}</span>
          </label>
          {view.instalments && <p className="text-sm">{labels.squadInstalmentsNote}</p>}
          <button type="submit" className={primary} disabled={busy} data-testid="squad-pay-my-share">
            {labels.squadPayMyShare}
          </button>
        </form>
      )}
      {seat.mine && (seat.status === "joined" || seat.status === "open" || seat.status === "paying") && order && (
        <div className="space-y-1">
          {seat.status === "joined" && <p className="text-sm">{labels.squadPayWithin}</p>}
          {/* Back to one's own seat through the link: the time to pay starts again if nobody took it. */}
          <button type="button" className={primary} disabled={busy} onClick={() => (seat.status === "paying" ? window.location.assign(order) : void join(true))} data-testid="squad-continue-pay">
            {labels.squadContinuePay}
          </button>
        </div>
      )}
      {!seat.mine && (seat.status === "joined" || seat.status === "paying") && (
        <p className="font-semibold" data-testid="squad-taken">
          {labels.squadTaken}
        </p>
      )}
      {seat.mine && seat.status === "paid" && (
        <div className={`${box} space-y-2`} data-testid="squad-paid-mine">
          <p className="font-semibold">{labels.squadPaidMine}</p>
          {order && (
            <a href={order} className={primary} data-testid="squad-open-ticket">
              {labels.squadOpenTicket}
            </a>
          )}
        </div>
      )}
      {seat.canClaim && !seat.claimPending && (
        <div className={`${box} space-y-2`} data-testid="squad-claim">
          <p>{fill(labels.squadCoveredFriend, { leader: view.leaderName })}</p>
          {view.account ? (
            <label className="block space-y-1">
              <span className="text-sm font-semibold">{labels.squadJoinName}</span>
              <input ref={claimName} name="claimName" className={input} maxLength={40} autoComplete="given-name" data-testid="squad-claim-name" />
              <span className="block text-xs">{fill(labels.squadJoinNameHint, { leader: view.leaderName })}</span>
            </label>
          ) : (
            <p className="text-xs" data-testid="squad-claim-sign-in">
              {labels.squadClaimSignIn}
            </p>
          )}
          <button type="button" className={primary} disabled={busy} onClick={() => void claim()} data-testid="squad-claim-button">
            {labels.squadClaim}
          </button>
        </div>
      )}
      {seat.claimPending && (
        <p className={`${box} font-semibold`} data-testid="squad-claim-pending">
          {fill(labels.squadClaimPending, { leader: view.leaderName })}
        </p>
      )}
      {seat.status === "claimed" && seat.mine && (
        <div className={`${box} space-y-2`} data-testid="squad-claimed">
          <p className="font-semibold">{labels.squadClaimed}</p>
          <a href={`/wallet?lang=${locale}`} className={primary} data-testid="squad-open-wallet">
            {labels.squadOpenWallet}
          </a>
        </div>
      )}
      {seat.status === "released" && (
        <div className="space-y-1" data-testid="squad-released" data-reason={seat.releasedBy}>
          <p className="font-semibold">
            {seat.releasedBy === "leader" ? fill(labels.squadReleasedLeader, { leader: view.leaderName }) : seat.releasedBy === "squad" ? fill(labels.squadReleasedSquad, { leader: view.leaderName }) : labels.squadReleased}
          </p>
          {seat.refunded && <p data-testid="squad-refunded">{labels.squadRefunded}</p>}
        </div>
      )}
      {seat.refunded && seat.status !== "released" && <p data-testid="squad-refunded">{labels.squadRefunded}</p>}
      {action && <ProblemBox labels={labels} problem={action} />}
      <a href={base} className="block text-sm font-semibold underline">
        {labels.backToShop}
      </a>
    </div>
  );
}
