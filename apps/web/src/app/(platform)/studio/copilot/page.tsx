// The organiser AI copilot (step 11, H1): a brief in Romanian or English to a draft event, products,
// prices and a themed shop, saved as an AI draft to review and publish in the builder. Owners and
// admins only (the people who design the shop).
import { getTranslations } from "next-intl/server";
import { listBrands } from "@/lib/organisers/domain";
import { requireStudio, studioTx } from "@/lib/studio/context";
import { aiConfigured } from "@/lib/ai/client";
import { MAX_BRIEF } from "@/lib/ai/config";
import { CopilotClient } from "@/components/studio/copilot-client";

export const metadata = { title: "AI copilot" };

export default async function CopilotPage() {
  const s = await requireStudio();
  const t = await getTranslations("copilot");
  const canDesign = s.active.role === "owner" || s.active.role === "admin";
  const brands = await studioTx(s, (c) => listBrands(c));
  return (
    <section className="space-y-4">
      <h1 className="text-2xl font-bold">{t("title")}</h1>
      <p className="max-w-2xl text-sm text-muted-foreground">{t("lead")}</p>
      {canDesign ? (
        <CopilotClient brands={brands.map((b) => ({ id: b.id, name: b.name }))} demo={!aiConfigured()} maxBrief={MAX_BRIEF} />
      ) : (
        <p className="rounded-md border p-4 text-sm" data-testid="copilot-designers-only">
          {t("designersOnly")}
        </p>
      )}
    </section>
  );
}
