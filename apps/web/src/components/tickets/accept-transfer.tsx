"use client";
// Accept a transfer (step 9): the ticket is reissued to the signed-in account; the page then opens it.
import { useState } from "react";
import { useTranslations } from "next-intl";
import { call } from "./api";

export function AcceptTransfer({ token }: { token: string }) {
  const t = useTranslations("transfer");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  return (
    <div className="space-y-2">
      <button
        type="button"
        className="rounded-md bg-foreground px-3 py-2 font-semibold text-background disabled:opacity-50"
        disabled={busy}
        data-testid="transfer-accept"
        onClick={async () => {
          setBusy(true);
          setError(null);
          const a = await call<{ ticketId?: string }>("POST", `/api/fan/ticket-transfers/${token}/accept`, {});
          if (a.status === 200 && a.body.ticketId) {
            // eslint-disable-next-line @next/next/no-location-assign-relative-destination
            window.location.assign(`/wallet/tickets/${a.body.ticketId}`);
            return;
          }
          setBusy(false);
          setError(a.body.code ?? "EPS-UNAVAILABLE");
        }}
      >
        {t("accept")}
      </button>
      {error && (
        <p role="alert" className="text-sm" data-testid="transfer-error">
          {t.has(`errors.${error}`) ? t(`errors.${error}`) : t("errors.other", { code: error })}
        </p>
      )}
    </div>
  );
}
