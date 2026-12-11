"use client";

import { useSyncExternalStore } from "react";

import { tokenFromHash } from "@/lib/auth";

function subscribe(onChange: () => void) {
  window.addEventListener("hashchange", onChange);
  return () => window.removeEventListener("hashchange", onChange);
}

// The token in the page's fragment (#token=…) from a link in a mail: "" when
// there is none, null while rendering on the server, which never sees the
// fragment.
export function useLinkToken(): string | null {
  return useSyncExternalStore(
    subscribe,
    () => tokenFromHash(window.location.hash),
    () => null,
  );
}
