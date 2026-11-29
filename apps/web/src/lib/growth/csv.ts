// The audience CSV (step 10, audience spec): one row per buyer with their consent, safe to open in
// a spreadsheet. A cell that starts with = + - @ (or a tab or carriage return) is prefixed with an
// apostrophe so it is never run as a formula (CSV injection); cells with a comma, quote or line
// break are quoted with quotes doubled.
import type { Buyer } from "./types";

const FORMULA = /^[=+\-@\t\r]/;

export function csvCell(v: string | number | boolean | null | undefined): string {
  let s = v === null || v === undefined ? "" : String(v);
  if (FORMULA.test(s)) s = `'${s}`;
  if (/[",\r\n]/.test(s)) s = `"${s.replace(/"/g, '""')}"`;
  return s;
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
  return [AUDIENCE_HEADER.join(","), ...buyers.map(audienceRow)].join("\r\n") + "\r\n";
}
