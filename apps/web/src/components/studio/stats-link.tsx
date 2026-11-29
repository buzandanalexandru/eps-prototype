"use client";
// The promoter's read-only stats link (step 10): made by a server action whose answer carries the
// token once; it is shown here only, never put in an address.
import { useActionState } from "react";
import { useTranslations } from "next-intl";
import { Button } from "@/components/ui/button";
import { CopyButton } from "@/components/studio/copy-button";
import { useHydrated } from "@/lib/use-hydrated";
import { statsLinkAction, type StatsLinkState } from "@/app/(platform)/studio/events/[id]/promoters/actions";

export function StatsLink({ eventId, promoterId, hasLink, origin }: { eventId: string; promoterId: string; hasLink: boolean; origin: string }) {
  const t = useTranslations("growth");
  const [state, action, pending] = useActionState<StatsLinkState>(statsLinkAction.bind(null, eventId, promoterId), {});
  const ready = useHydrated();
  const url = state.token ? `${origin}/promoter/${state.token}` : null;
  return (
    <form action={action} className="flex min-w-0 flex-wrap items-center gap-2">
      <Button type="submit" size="sm" variant="outline" disabled={pending || !ready} data-testid="stats-link">
        {hasLink || url ? t("newStatsLink") : t("makeStatsLink")}
      </Button>
      {url && (
        <span role="status" className="min-w-0 text-xs break-all">
          {t("statsLinkOnce")} <code data-testid="stats-url">{url}</code> <CopyButton value={url} />
        </span>
      )}
      {state.error && (
        <span role="alert" className="text-xs text-destructive">
          {t("error", { code: state.error })}
        </span>
      )}
    </form>
  );
}
