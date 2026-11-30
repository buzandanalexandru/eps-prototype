"use client";
// The copilot screen's island (step 11): the brief form, streamed progress (event, tickets, shop) and
// the result: the AI draft banner, the draft's prices (all-in by the fee policy, computed by the
// platform) and links to review it in the builder. The brief stays in the form on any failure.
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import { useState } from "react";
import { formatMoney } from "@/lib/pricing/money";
import type { Currency } from "@/lib/pricing/money";
import { useHydrated } from "@/lib/use-hydrated";
import { Button } from "@/components/ui/button";
import { Label, Select, Textarea } from "@/components/ui/field";

type Part = "event" | "products" | "storefront";
type Summary = {
  eventId: string;
  storefront: "replaced" | "event_page_added";
  currency: string;
  feePolicy: string;
  products: { name: { ro: string; en: string }; faceMinor: number; allInMinor: number }[];
};
type Done =
  | { status: "saved"; summary: Summary }
  | { status: "invalid"; failed: Part[] }
  | { status: "refused" | "unavailable" | "rate_limited" | "budget" | "brief_too_long" | "error"; retryAt?: string };

const PARTS: Part[] = ["event", "products", "storefront"];

export function CopilotClient({ brands, demo, maxBrief }: { brands: { id: string; name: string }[]; demo: boolean; maxBrief: number }) {
  const t = useTranslations("copilot");
  const locale = useLocale();
  const hydrated = useHydrated();
  const [busy, setBusy] = useState(false);
  const [progress, setProgress] = useState<Partial<Record<Part, "valid" | "invalid">>>({});
  const [done, setDone] = useState<Done | null>(null);
  const [brandId, setBrandId] = useState(brands[0]?.id ?? "");

  async function submit(e: React.FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const brief = String(new FormData(e.currentTarget).get("brief") ?? "").trim();
    if (!brief) return;
    setBusy(true);
    setDone(null);
    setProgress({});
    try {
      const res = await fetch("/api/studio/copilot", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ brandId, brief }) });
      if (!res.ok || !res.body) {
        const b = (await res.json().catch(() => ({}))) as { code?: string; retryAt?: string };
        setDone({ status: (["rate_limited", "budget", "brief_too_long"].includes(b.code ?? "") ? b.code : "error") as "error", retryAt: b.retryAt });
        return;
      }
      const reader = res.body.getReader();
      const dec = new TextDecoder();
      let buf = "";
      for (;;) {
        const { value, done: end } = await reader.read();
        if (end) break;
        buf += dec.decode(value, { stream: true });
        let nl;
        while ((nl = buf.indexOf("\n")) >= 0) {
          const line = buf.slice(0, nl);
          buf = buf.slice(nl + 1);
          if (!line) continue;
          const m = JSON.parse(line) as { type: string; part?: Part; state?: "valid" | "invalid" } & Done;
          if (m.type === "progress" && m.part) setProgress((p) => ({ ...p, [m.part!]: m.state }));
          if (m.type === "done") setDone(m);
        }
      }
    } catch {
      setDone({ status: "unavailable" });
    } finally {
      setBusy(false);
    }
  }

  const retry = done && "retryAt" in done && done.retryAt ? new Date(done.retryAt).toLocaleTimeString(locale === "ro" ? "ro-RO" : "en-GB", { hour: "2-digit", minute: "2-digit" }) : null;
  return (
    <div className="max-w-2xl space-y-4" data-testid="copilot" data-hydrated={hydrated ? "yes" : "no"}>
      <p role="note" className="rounded-md border border-amber-500/60 bg-amber-50 p-3 text-sm dark:bg-amber-900/20" data-testid="copilot-model-label">
        {demo ? t("demoModel") : t("realModel")} {t("dataNote")}
      </p>
      <form onSubmit={submit} className="space-y-3" data-testid="copilot-form">
        {brands.length > 1 && (
          <Label>
            {t("brand")}
            <Select value={brandId} onChange={(e) => setBrandId(e.target.value)} name="brandId">
              {brands.map((b) => (
                <option key={b.id} value={b.id}>
                  {b.name}
                </option>
              ))}
            </Select>
          </Label>
        )}
        <Label>
          {t("briefLabel")}
          <Textarea name="brief" required maxLength={maxBrief} rows={4} placeholder={t("briefPlaceholder")} data-testid="copilot-brief" />
        </Label>
        <Button type="submit" disabled={!hydrated || busy || !brandId} data-testid="copilot-run">
          {busy ? t("running") : t("run")}
        </Button>
      </form>
      {(busy || Object.keys(progress).length > 0) && (
        <ol className="space-y-1 text-sm" data-testid="copilot-progress" aria-live="polite">
          {PARTS.map((p) => (
            <li key={p} data-part={p} data-state={progress[p] ?? "pending"}>
              {t(`part.${p}`)}: {t(`state.${progress[p] ?? "pending"}`)}
            </li>
          ))}
        </ol>
      )}
      {done?.status === "saved" && (
        <div className="space-y-3 rounded-md border p-4" data-testid="copilot-result" data-event={done.summary.eventId}>
          <p role="status" className="font-semibold" data-testid="ai-draft-banner">
            {t("aiDraftBanner")}
          </p>
          <p className="text-sm">{done.summary.storefront === "replaced" ? t("shopReplaced") : t("shopPageAdded")}</p>
          <ul className="space-y-1 text-sm" data-testid="copilot-prices">
            {done.summary.products.map((p, i) => (
              <li key={i} className="break-words">
                {(locale === "ro" ? p.name.ro : p.name.en) || p.name.ro || p.name.en}:{" "}
                {t("price", {
                  face: formatMoney(p.faceMinor, done.summary.currency as Currency, locale === "ro" ? "ro-RO" : "en-GB"),
                  allIn: formatMoney(p.allInMinor, done.summary.currency as Currency, locale === "ro" ? "ro-RO" : "en-GB"),
                })}
              </li>
            ))}
          </ul>
          <p className="text-xs text-muted-foreground">{t("feeNote", { policy: done.summary.feePolicy })}</p>
          <div className="flex flex-wrap gap-2">
            <Button asChild>
              <Link href={`/studio/builder?brand=${brandId}`} data-testid="copilot-open-builder">
                {t("openBuilder")}
              </Link>
            </Button>
            <Button asChild variant="outline">
              <Link href={`/studio/events/${done.summary.eventId}`} data-testid="copilot-open-event">
                {t("openEvent")}
              </Link>
            </Button>
          </div>
        </div>
      )}
      {done && done.status !== "saved" && (
        <p role="alert" className="rounded-md border border-destructive/50 p-3 text-sm" data-testid="copilot-error" data-code={done.status}>
          {done.status === "invalid"
            ? t("invalid", { parts: done.failed.map((p) => t(`part.${p}`)).join(", ") })
            : t(`error.${done.status}`, { time: retry ?? "", max: maxBrief })}{" "}
          {t("byHand")}
        </p>
      )}
    </div>
  );
}
