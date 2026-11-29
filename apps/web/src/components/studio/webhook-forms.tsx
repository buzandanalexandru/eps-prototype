"use client";
// The webhook endpoint form and the secret rotation (step 10): the secret is shown once, in this
// answer only. The demo receiver button (sample organisers) fills the address field.
import { useActionState, useEffect, useRef } from "react";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { Button } from "@/components/ui/button";
import { Input, Label } from "@/components/ui/field";
import { CopyButton } from "@/components/studio/copy-button";
import { useHydrated } from "@/lib/use-hydrated";
import { createWebhookAction, rotateWebhookAction, type SecretState } from "@/app/(platform)/studio/webhooks/actions";

function Secret({ state }: { state: SecretState }) {
  const t = useTranslations("growth");
  if (state.error)
    return (
      <p role="alert" className="text-sm font-semibold text-destructive" data-testid="webhook-error">
        {t("error", { code: state.error })}
      </p>
    );
  if (!state.secret) return null;
  return (
    <div role="status" className="space-y-1 rounded-md border border-amber-500/60 bg-amber-50 p-2 text-sm dark:bg-amber-900/20">
      <p className="font-semibold">{t("secretOnce")}</p>
      <p className="break-all">
        <code data-testid="webhook-secret">{state.secret}</code> <CopyButton value={state.secret} />
      </p>
    </div>
  );
}

export function WebhookCreate({ types, sinkUrl }: { types: string[]; sinkUrl: string | null }) {
  const t = useTranslations("growth");
  const [state, action, pending] = useActionState(createWebhookAction, {});
  const url = useRef<HTMLInputElement>(null);
  const router = useRouter();
  const ready = useHydrated();
  useEffect(() => {
    if (state.secret) router.refresh();
  }, [state.secret, state.at, router]);
  return (
    <form action={action} className="space-y-3" data-testid="webhook-form">
      <Label>
        {t("webhookUrl")}
        <Input ref={url} name="url" type="url" required placeholder="https://crm.example.com/eps" data-testid="webhook-url" />
      </Label>
      {sinkUrl && (
        <Button type="button" size="sm" variant="outline" disabled={!ready} onClick={() => url.current && (url.current.value = sinkUrl)} data-testid="use-sink">
          {t("useSink")}
        </Button>
      )}
      <fieldset className="space-y-1">
        <legend className="text-sm font-medium">{t("eventTypes")}</legend>
        {types.map((ty) => (
          <label key={ty} className="flex items-center gap-2 text-sm">
            <input type="checkbox" name="eventTypes" value={ty} defaultChecked={ty === "order.paid"} data-testid={`type-${ty}`} />
            <code>{ty}</code>
          </label>
        ))}
      </fieldset>
      <Button type="submit" disabled={pending || !ready} data-testid="webhook-add">
        {t("addWebhook")}
      </Button>
      <Secret state={state} />
    </form>
  );
}

export function WebhookRotate({ id }: { id: string }) {
  const t = useTranslations("growth");
  const [state, action, pending] = useActionState(rotateWebhookAction.bind(null, id), {});
  return (
    <form action={action} className="space-y-2">
      <Button type="submit" size="sm" variant="outline" disabled={pending} data-testid="webhook-rotate">
        {t("rotate")}
      </Button>
      <Secret state={state} />
    </form>
  );
}

/** After a test event or a redelivery, the log refreshes every 2 s for 20 s (the worker sends within seconds). */
export function RefreshFor({ seconds }: { seconds: number }) {
  const router = useRouter();
  useEffect(() => {
    const end = Date.now() + seconds * 1000;
    const t = setInterval(() => {
      if (Date.now() > end) clearInterval(t);
      else router.refresh();
    }, 2000);
    return () => clearInterval(t);
  }, [router, seconds]);
  return null;
}
