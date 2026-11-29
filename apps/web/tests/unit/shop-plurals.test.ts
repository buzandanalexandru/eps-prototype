// Step 9 review 17: ticket counts in the shop use the language's plural forms.
import { describe, expect, it } from "vitest";
import { tickets } from "@/lib/storefront/labels";

describe("ticket counts", () => {
  it("English: one and other", () => {
    expect(tickets(1, "en")).toBe("1 ticket");
    expect(tickets(2, "en")).toBe("2 tickets");
  });
  it("Romanian: one, few and other (de)", () => {
    expect(tickets(1, "ro")).toBe("1 bilet");
    expect(tickets(2, "ro")).toBe("2 bilete");
    expect(tickets(19, "ro")).toBe("19 bilete");
    expect(tickets(20, "ro")).toBe("20 de bilete");
    expect(tickets(1000, "ro")).toBe("1000 de bilete");
  });
});
