// A lottery sale (step 9, E9): one static page like every shop page; its island reads ?id=<lottery>
// in the browser and asks the core for the lottery (with the visitor's own registration). Nothing
// in the URL is trusted: the core decides everything.
import { Lottery } from "@/components/storefront/lottery";
import { coreBaseUrl } from "@/lib/core/url";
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
  return shopMetadata(brand, locale, { kind: "lottery" });
}

export default async function ShopLottery({ params }: P) {
  const { brand, locale } = await params;
  // The published order is served by the core's public host, a page at a time with an immutable
  // cache (review 11: never a large answer through the web app).
  const core = coreBaseUrl();
  const orderBase = core ? `${core}/v1/shop/lotteries/` : "/api/shop/lotteries/";
  return renderShop(brand, locale, { kind: "lottery" }, ({ locale: loc, base }) => <Lottery labels={SHOP_LABELS[loc]} locale={loc} base={base} orderBase={orderBase} />);
}
