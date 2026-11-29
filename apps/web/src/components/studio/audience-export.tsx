"use client";
// The audience export's download (step 10): one part of at most 2,000 buyers at a time; when there
// are more, the next part's button appears. Each part is audited by the core.
import { useState } from "react";
import { useTranslations } from "next-intl";
import { Button } from "@/components/ui/button";
import { useHydrated } from "@/lib/use-hydrated";

export function AudienceExport({ scope, testId }: { scope: "consenting" | "all"; testId: string }) {
  const t = useTranslations("growth");
  const [part, setPart] = useState(1);
  const [after, setAfter] = useState("");
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<string | null>(null);
  const [done, setDone] = useState(false);
  const ready = useHydrated();
  const run = async () => {
    setBusy(true);
    setMsg(null);
    try {
      const q = new URLSearchParams({ scope, page: String(part), ...(after ? { after } : {}) });
      const r = await fetch(`/api/studio/audience/export?${q}`, { cache: "no-store" });
      if (!r.ok) {
        const j = (await r.json().catch(() => ({}))) as { code?: string };
        setMsg(t("exportFailed", { code: j.code ?? String(r.status) }));
        return;
      }
      const blob = await r.blob();
      const next = decodeURIComponent(r.headers.get("X-EPS-Next") ?? "");
      const rows = Number(r.headers.get("X-EPS-Rows") ?? "0");
      const name = /filename="([^"]+)"/.exec(r.headers.get("Content-Disposition") ?? "")?.[1] ?? "audience.csv";
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = name;
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 10_000);
      setMsg(t("exported", { rows, part }));
      if (next) {
        setAfter(next);
        setPart(part + 1);
      } else setDone(true);
    } catch {
      setMsg(t("exportFailed", { code: "network" }));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="flex flex-wrap items-center gap-2" data-testid={testId}>
      <Button type="button" size="sm" variant="outline" disabled={busy || done || !ready} onClick={() => void run()} data-testid={`${testId}-button`}>
        {part === 1 ? t(scope === "all" ? "exportAll" : "exportConsenting") : t("exportPart", { part })}
      </Button>
      {msg && (
        <span role="status" className="text-xs" data-testid={`${testId}-status`}>
          {msg}
        </span>
      )}
    </div>
  );
}
