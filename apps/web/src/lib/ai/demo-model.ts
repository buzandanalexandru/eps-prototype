// The demo model (step 11): what a deployment without ANTHROPIC_API_KEY uses (previews, local runs,
// the e2e tests). It returns canned answers through the same tools, so every check, save and screen
// runs for real, and the screens label it "Demo model: answers are canned"; it never claims to be
// Claude. Deterministic: the copilot's draft is a fixed beach festival dated from today; the
// concierge picks the cheapest ticket for the party size the fan typed.
import { addDays } from "../catalogue/time";
import { templateTokens } from "../storefront/templates";
import { lastToolResults, scriptedTurn, type ClientKind, type ModelClient, type ModelRequest, type ModelTurn, type ScriptedTurn } from "./model-client";

export const DEMO_MODEL = "eps-demo-model";

function firstUserText(req: ModelRequest): string {
  const m = req.messages[0];
  return typeof m?.content === "string" ? m.content : "";
}

/** The canned copilot draft for an organiser context (today, languages). */
export function demoDraft(today: string) {
  const first = addDays(today, 60);
  const t = templateTokens("festival");
  return {
    event: {
      name: { ro: "Festival pe plajă (demo)", en: "Beach festival (demo)" },
      description: {
        ro: "Trei zile de muzică electronică pe plajă. Draft de exemplu, făcut de modelul demo: verifică și modifică totul înainte de publicare.",
        en: "Three days of electronic music on the beach. A sample draft from the demo model: check and edit everything before publishing.",
      },
      timezone: "Europe/Bucharest",
      first_day: first,
      last_day: addDays(first, 2),
      opens: "16:00",
      closes: "04:00",
      venue: { name: "Plaja Costinești", address: "Costinești, Constanța, România" },
      lineup: [],
      min_age: 16,
      max_per_account: 8,
    },
    products: {
      pools: [
        { key: "general", name: "General", capacity: 15000, scope: "event" },
        { key: "vip", name: "VIP", capacity: 1000, scope: "event" },
        { key: "camping", name: "Camping", capacity: 3000, scope: "event" },
      ],
      products: [
        {
          key: "general-pass",
          type: "pass",
          name: { ro: "Abonament general", en: "General pass" },
          perks: [{ ro: "Acces în toate cele trei zile", en: "Entry on all three days" }],
          zone: "General",
          day: null,
          pool_keys: ["general"],
          max_per_order: 8,
          ladder: { mode: "by_date", steps: [{ from_day: null, after_sold: null, price_minor: 29900 }, { from_day: addDays(today, 30), after_sold: null, price_minor: 34900 }] },
        },
        {
          key: "vip-pass",
          type: "pass",
          name: { ro: "Abonament VIP", en: "VIP pass" },
          perks: [{ ro: "Zonă VIP cu vedere la scenă", en: "VIP area facing the stage" }],
          zone: "VIP",
          day: null,
          pool_keys: ["vip"],
          max_per_order: 4,
          ladder: { mode: "by_date", steps: [{ from_day: null, after_sold: null, price_minor: 59900 }, { from_day: addDays(today, 30), after_sold: null, price_minor: 69900 }] },
        },
        {
          key: "camping",
          type: "add_on",
          name: { ro: "Loc de camping", en: "Camping spot" },
          perks: [],
          zone: null,
          day: null,
          pool_keys: ["camping"],
          max_per_order: 4,
          ladder: { mode: "by_date", steps: [{ from_day: null, after_sold: null, price_minor: 9900 }] },
        },
      ],
    },
    storefront: {
      template_id: "festival",
      mode: t.mode,
      light: t.light,
      dark: t.dark,
      font_heading: t.fontHeading,
      font_body: t.fontBody,
      radius: t.radius,
      tagline: { ro: "Trei zile de muzică pe plajă.", en: "Three days of music on the beach." },
    },
  };
}

function copilotTurn(req: ModelRequest, n: number): ScriptedTurn {
  if (n > 0) return { text: "The demo draft is ready.", stopReason: "end_turn" };
  const ctx = /<organiser_context>\n(.*)\n<\/organiser_context>/.exec(firstUserText(req))?.[1];
  let today = new Date().toISOString().slice(0, 10);
  try {
    const parsed = JSON.parse(ctx ?? "{}") as { today?: string };
    if (parsed.today && /^\d{4}-\d{2}-\d{2}$/.test(parsed.today)) today = parsed.today;
  } catch {
    /* the default date */
  }
  const d = demoDraft(today);
  return {
    toolCalls: [
      { name: "propose_event", input: d.event },
      { name: "propose_products", input: d.products },
      { name: "propose_storefront", input: d.storefront },
    ],
  };
}

function conciergeTurn(req: ModelRequest, n: number): ScriptedTurn {
  if (n === 0) return { toolCalls: [{ name: "search_products", input: { query: null, max_price_minor: null, day: null } }] };
  const found = lastToolResults(req)[0];
  let products: { product_id: string; type: string; all_in_minor: number; days: string[] }[] = [];
  try {
    products = (JSON.parse(found?.text ?? "{}") as { products?: typeof products }).products ?? [];
  } catch {
    products = [];
  }
  const text = firstUserText(req);
  const ro = text.includes("<shop_language>ro</shop_language>");
  const fan = /<fan_message>\n([\s\S]*)\n<\/fan_message>/.exec(text)?.[1] ?? "";
  const n2 = Number(/\b([1-9]|10)\b/.exec(fan)?.[1] ?? "2");
  const ticket = products.filter((p) => p.type !== "add_on").sort((a, b) => a.all_in_minor - b.all_in_minor)[0];
  if (!ticket) return { text: ro ? "Nu am găsit bilete disponibile." : "I found no tickets on sale.", stopReason: "end_turn" };
  return {
    toolCalls: [
      {
        name: "suggest_cart",
        input: {
          items: [{ product_id: ticket.product_id, quantity: n2, day: ticket.days[0] ?? null }],
          party_size: n2,
          budget_per_person_minor: null,
          note: ro ? `Sugestie demo: cel mai ieftin bilet disponibil, pentru ${n2} persoane.` : `Demo suggestion: the cheapest ticket on sale, for ${n2} people.`,
        },
      },
    ],
  };
}

export class DemoModelClient implements ModelClient {
  readonly kind: ClientKind = "demo";
  private turns = 0;
  async run(req: ModelRequest): Promise<ModelTurn> {
    const n = this.turns++;
    const t = req.feature === "copilot" ? copilotTurn(req, n) : conciergeTurn(req, n);
    return { ...scriptedTurn(t, n, DEMO_MODEL), usage: { inputTokens: 0, outputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0 } };
  }
}
