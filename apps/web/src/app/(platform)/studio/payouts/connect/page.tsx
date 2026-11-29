// The simulated "connect your merchant account" step (step 10, A5 Thin): it stands for a
// provider's onboarding page and collects nothing: no bank account, no card, no identity papers.
import Link from "next/link";
import { redirect } from "next/navigation";
import { getTranslations } from "next-intl/server";
import { requireStudio } from "@/lib/studio/context";
import { Card } from "@/components/ui/field";
import { Button } from "@/components/ui/button";
import { connectOwnAction } from "../actions";

export const metadata = { title: "Connect (simulated)" };
export const dynamic = "force-dynamic";

export default async function ConnectPage() {
  const s = await requireStudio();
  if (s.active.role !== "owner") redirect("/studio/payouts?error=owner_only");
  const t = await getTranslations("growth");
  return (
    <section className="mx-auto max-w-md space-y-4">
      <Card>
        <p className="text-xs font-semibold uppercase tracking-wide text-amber-700 dark:text-amber-300" data-testid="connect-simulated">
          {t("simulatedProvider")}
        </p>
        <h1 className="text-xl font-bold">{t("connectTitle", { name: s.active.name })}</h1>
        <p className="text-sm">{t("connectLead")}</p>
        <form action={connectOwnAction} data-testid="connect-form">
          <Button type="submit" data-testid="connect-authorise">
            {t("connectAuthorise")}
          </Button>
        </form>
        <Link href="/studio/payouts" className="text-sm text-primary hover:underline">
          {t("cancel")}
        </Link>
      </Card>
    </section>
  );
}
