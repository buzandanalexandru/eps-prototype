"use server";
// Studio's door (step 7 review D-d): revoke a door device at once.
import { redirect } from "next/navigation";
import { organiserCore } from "@/lib/checkout/studio-core";
import { requireActive } from "@/lib/studio/context";

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

export async function revokeDeviceAction(fd: FormData) {
  await requireActive();
  const event = String(fd.get("event") ?? "");
  const device = String(fd.get("device") ?? "");
  if (!UUID.test(event) || !UUID.test(device)) redirect("/studio/events");
  const r = await organiserCore("POST", `/v1/organiser/events/${event}/door/devices/${device}/revoke`, {});
  redirect(`/studio/events/${event}/door${r.ok ? "?revoked=1" : `?error=${encodeURIComponent(r.code)}`}`);
}
