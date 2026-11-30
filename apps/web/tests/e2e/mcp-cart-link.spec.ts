// Spec ai-agent-access (step 11, H3): an AI assistant finds the sample Galaxia event over MCP and
// hands the fan a cart link; the organiser's shop opens with the items in the cart at all-in prices,
// nothing held before the fan continues. An altered link opens the shop with an empty cart.
import { expect, expectNoHorizontalScroll, test } from "./fixtures";

type ToolResult = { result: { structuredContent: Record<string, unknown>; isError?: boolean } };

test("Link opens a pre-filled cart; an altered link opens an empty one", async ({ page, request }) => {
  let id = 0;
  const mcp = async (name: string, args: unknown) => {
    const res = await request.post("/api/mcp", {
      headers: { "content-type": "application/json", accept: "application/json, text/event-stream", "mcp-protocol-version": "2025-06-18" },
      data: { jsonrpc: "2.0", id: ++id, method: "tools/call", params: { name, arguments: args } },
    });
    expect(res.status()).toBe(200);
    return ((await res.json()) as ToolResult).result;
  };
  const found = await mcp("search_events", { query: "Galaxia" });
  const ev = (found.structuredContent.events as { event_id: string; sample_data: boolean; shop_url: string }[]).find((e) => e.shop_url.includes("/e/galaxia-2027"))!;
  expect(ev.sample_data).toBe(true);
  const details = await mcp("get_event", { event_id: ev.event_id });
  const products = details.structuredContent.products as { product_id: string; type: string; name: string; availability: string; days: string[]; needs_time_choice: boolean }[];
  const ticket = products.find((p) => p.type !== "add_on" && p.availability !== "sold_out" && !p.days.length && !p.needs_time_choice)!;
  const link = await mcp("create_cart_link", { event_id: ev.event_id, items: [{ product_id: ticket.product_id, quantity: 2 }] });
  const url = new URL(link.structuredContent.cart_url as string);

  await page.goto(url.pathname);
  await expect(page).toHaveURL(/\/s\/nibiru\/(en|ro)\/e\/galaxia-2027$/);
  await expect(page.getByTestId("cart-handoff")).toHaveAttribute("data-state", "link");
  await expect(page.getByTestId("shop-tickets")).toHaveAttribute("data-availability", "ok");
  await expect(page.locator(`[data-testid=ticket-card][data-product="${ticket.product_id}"] [data-testid=qty]`)).toHaveText("2");
  await expectNoHorizontalScroll(page);

  // An altered token: the shop opens with an empty cart and a short message.
  const token = url.pathname.split("/").pop()!;
  const [payload, mac] = token.split(".");
  await page.goto(`/api/mcp/cart/${payload}.${mac.slice(0, -2)}xx`);
  await expect(page.getByTestId("cart-handoff")).toHaveAttribute("data-state", "expired");
  await expect(page.locator(`[data-testid=ticket-card][data-product="${ticket.product_id}"] [data-testid=qty]`)).toHaveText("0");
});
