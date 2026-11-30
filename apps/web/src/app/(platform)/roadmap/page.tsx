// /roadmap (step 12, scale-proof "Roadmap page"): what is next (refunds and cancellation first),
// what was cut on purpose and what is out of scope, plus the prototype's known limits. Static text
// from lib/scale/roadmap.ts and messages; nothing links to a screen.
import { getTranslations } from "next-intl/server";
import { ROADMAP } from "@/lib/scale/roadmap";

export async function generateMetadata() {
  const t = await getTranslations("roadmap");
  return { title: t("title") };
}

export default async function RoadmapPage() {
  const t = await getTranslations("roadmap");
  const section = (key: "next" | "cut" | "out", title: string) => (
    <section className="space-y-2" data-testid={`roadmap-${key}`}>
      <h2 className="text-xl font-semibold">{title}</h2>
      <ul className="space-y-2">
        {ROADMAP[key].map((id) => (
          <li key={id} data-testid={`roadmap-item-${id}`}>
            <span className="font-medium">{t(`items.${id}.name`)}</span>
            {/^[A-J]\d+$/.test(id) && <span className="ml-1 text-xs text-muted-foreground">({id})</span>}
            <span className="block text-sm text-muted-foreground">{t(`items.${id}.why`)}</span>
          </li>
        ))}
      </ul>
    </section>
  );
  return (
    <article className="max-w-2xl space-y-8">
      <header className="space-y-2">
        <h1 className="text-3xl font-bold">{t("title")}</h1>
        <p className="text-muted-foreground">{t("lead")}</p>
      </header>
      {section("next", t("nextTitle"))}
      {section("cut", t("cutTitle"))}
      {section("out", t("outTitle"))}
      <section className="space-y-2" data-testid="roadmap-limits">
        <h2 className="text-xl font-semibold">{t("limitsTitle")}</h2>
        <p className="text-sm text-muted-foreground">{t("limitsLead")}</p>
        <ul className="list-disc space-y-1 pl-5 text-sm">
          {ROADMAP.limits.map((id) => (
            <li key={id}>{t(`limits.${id}`)}</li>
          ))}
        </ul>
      </section>
    </article>
  );
}
