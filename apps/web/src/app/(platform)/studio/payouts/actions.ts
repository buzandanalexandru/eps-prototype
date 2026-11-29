"use server";
// The payment account's actions (step 10, A5 Thin, simulated): owners only.
import { redirect } from "next/navigation";
import { setPaymentAccount } from "@/lib/growth/payment-account";
import { requireActive, studioTx } from "@/lib/studio/context";

export async function connectOwnAction() {
  const s = await requireActive();
  if (s.active.role !== "owner") redirect("/studio/payouts?error=owner_only");
  await studioTx(s, (c) => setPaymentAccount(c, s.active.id, "own", s.user.id));
  redirect("/studio/payouts?saved=own");
}

export async function switchToPlatformAction() {
  const s = await requireActive();
  if (s.active.role !== "owner") redirect("/studio/payouts?error=owner_only");
  await studioTx(s, (c) => setPaymentAccount(c, s.active.id, "platform", s.user.id));
  redirect("/studio/payouts?saved=platform");
}
