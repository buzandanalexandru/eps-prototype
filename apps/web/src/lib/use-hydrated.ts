"use client";
// True once the island has hydrated (false on the server and in the first client render), so a
// control that needs its event handler stays disabled until it has one: a click or a submit before
// hydration would otherwise do nothing or reload the page and lose what was typed.
import { useSyncExternalStore } from "react";

const noop = () => () => {};

export function useHydrated(): boolean {
  return useSyncExternalStore(
    noop,
    () => true,
    () => false,
  );
}
