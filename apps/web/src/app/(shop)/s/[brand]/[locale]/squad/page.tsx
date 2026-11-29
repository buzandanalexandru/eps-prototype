// Squad buy (step 8, F1): one static page like every shop page. Its island reads the address in
// the browser: ?start=1&event=&v=&product=&size=[&instance=] starts a squad (the leader's name,
// then the hold), ?id=<squad> is the squad for its leader or a member, and ?join=<token> is what a
// friend's seat link shows. Nothing in the URL is trusted: the core decides everything.
import { Squad } from "@/components/storefront/squad";
import { SHOP_LABELS } from "@/lib/storefront/labels";
import { renderShop, shopMetadata } from "../../shop";

export const dynamic = "force-static";
export const revalidate = 3600;
export function generateStaticParams() {
  return [];
}

type P = { params: Promise<{ brand: string; locale: string }> };

export async function generateMetadata({ params }: P) {
  const { brand, locale } = await params;
  return shopMetadata(brand, locale, { kind: "squad" });
}

export default async function ShopSquad({ params }: P) {
  const { brand, locale } = await params;
  return renderShop(brand, locale, { kind: "squad" }, ({ locale: loc, base, cat }) => (
    <Squad
      labels={SHOP_LABELS[loc]}
      locale={loc}
      base={base}
      events={Object.fromEntries(Object.values(cat).map((e) => [e.id, { name: e.name, products: Object.fromEntries(e.products.map((p) => [p.id, p.name])), squadWindow: e.sale?.squad?.windowMinutes }]))}
    />
  ));
}
