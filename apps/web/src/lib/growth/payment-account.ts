// The organiser's payment account (step 10, A5 Thin, simulated): EPS as merchant, or the
// organiser's own merchant account connected through a simulated flow. No bank or card details are
// ever collected or stored, and no real payment is made; the reference is a simulated one.
import { randomBytes } from "node:crypto";
import type { ClientBase } from "pg";

export type PaymentAccount = { mode: "platform" | "own"; account_ref: string | null; updated_at: Date | null };
export type AccountChange = { mode: "platform" | "own"; account_ref: string | null; changed_at: Date };

export async function getPaymentAccount(c: ClientBase): Promise<PaymentAccount> {
  const r = await c.query<PaymentAccount>("select mode, account_ref, updated_at from control.payment_accounts limit 1");
  return r.rows[0] ?? { mode: "platform", account_ref: null, updated_at: null };
}

export async function accountChanges(c: ClientBase): Promise<AccountChange[]> {
  return (await c.query<AccountChange>("select mode, account_ref, changed_at from control.payment_account_changes order by changed_at desc limit 20")).rows;
}

/** A simulated merchant account reference (sim_acct_ and 12 letters or digits). */
export function simulatedAccountRef(): string {
  const a = "abcdefghijklmnopqrstuvwxyz0123456789";
  return "sim_acct_" + [...randomBytes(12)].map((b) => a[b % a.length]).join("");
}

/** Switches the account (owners only, checked by the caller); every switch is kept in the history. */
export async function setPaymentAccount(c: ClientBase, organiserId: string, mode: "platform" | "own", by: string): Promise<void> {
  const ref = mode === "own" ? simulatedAccountRef() : null;
  await c.query(
    `insert into control.payment_accounts (organiser_id, mode, account_ref, updated_by, updated_at) values ($1, $2, $3, $4, now())
     on conflict (organiser_id) do update set mode = excluded.mode, account_ref = excluded.account_ref, updated_by = excluded.updated_by, updated_at = now()`,
    [organiserId, mode, ref, by],
  );
  await c.query("insert into control.payment_account_changes (organiser_id, mode, account_ref, changed_by) values ($1, $2, $3, $4)", [organiserId, mode, ref, by]);
}

/** The account a payout week went to: the last switch before the week ended (or the current one). */
export function accountForWeek(changes: AccountChange[], weekEnd: string, current: PaymentAccount): { mode: "platform" | "own"; account_ref: string | null } {
  const end = new Date(`${weekEnd}T23:59:59Z`).getTime();
  const before = changes.filter((x) => x.changed_at.getTime() <= end).sort((a, b) => b.changed_at.getTime() - a.changed_at.getTime())[0];
  if (before) return before;
  const first = [...changes].sort((a, b) => a.changed_at.getTime() - b.changed_at.getTime())[0];
  return first ? { mode: "platform", account_ref: null } : current;
}
