// The audience CSV (step 10, audience spec; review M10): one row per buyer with their consent, safe
// to open in a spreadsheet. Every cell is quoted (quotes doubled), and any part of a cell that a
// spreadsheet could read as a formula is neutralised with an apostrophe: the cell's start and the
// start of every segment after a comma or a semicolon (a Romanian Excel splits on ";"), when it
// starts with = + - @, a tab or a carriage return (CSV injection).
import type { Buyer } from "./types";

const FORMULA = /^[=+\-@\t\r]/;

export function csvCell(v: string | number | boolean | null | undefined): string {
  const s = v === null || v === undefined ? "" : String(v);
  const safe = s
    .split(/([,;])/)
    .map((part) => (part === "," || part === ";" ? part : FORMULA.test(part.replace(/^ +/, "")) ? part.replace(/^( *)/, "$1'") : part))
    .join("");
  return `"${safe.replace(/"/g, '""')}"`;
}

export const AUDIENCE_HEADER = ["email", "name", "account", "orders", "spent_ron", "spent_eur", "last_order_at", "marketing_consent", "consent_at", "consent_wording_ro", "consent_wording_en"];

const major = (minor: number) => (minor / 100).toFixed(2);

export function audienceRow(b: Buyer): string {
  return [
    b.email,
    b.name,
    b.account ? "yes" : "no",
    b.orders,
    major(b.spentRonMinor),
    major(b.spentEurMinor),
    b.lastOrderAt,
    b.marketing ? "yes" : "no",
    b.consentAt ?? "",
    b.consentText?.ro ?? "",
    b.consentText?.en ?? "",
  ]
    .map(csvCell)
    .join(",");
}

/** One export part: the header row and the buyers, CRLF line ends. */
export function audienceCsv(buyers: Buyer[]): string {
  return [AUDIENCE_HEADER.map(csvCell).join(","), ...buyers.map(audienceRow)].join("\r\n") + "\r\n";
}
