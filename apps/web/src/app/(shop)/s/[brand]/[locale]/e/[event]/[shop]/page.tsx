import { notFound } from "next/navigation";
import { renderShop, shopMetadata } from "../../../../shop";

// Step 10 (B11): one of the event's extra shops (VIP, presale, a partner): only its products, from
// the same pools. Static like the event page, kept until the brand's next publish.
export const dynamic = "force-static";
export const revalidate = 3600;
export function generateStaticParams() {
  return [];
}

type P = { params: Promise<{ brand: string; locale: string; event: string; shop: string }> };

export async function generateMetadata({ params }: P) {
  const { brand, locale, event, shop } = await params;
  return shopMetadata(brand, locale, { kind: "event", slug: event, shop });
}

export default async function ShopChannelPage({ params }: P) {
  const { brand, locale, event, shop } = await params;
  if (!/^[a-z0-9][a-z0-9-]{0,39}$/.test(shop)) notFound();
  return renderShop(brand, locale, { kind: "event", slug: event, shop });
}
