"use client";

import { useTranslations } from "next-intl";
import { createContext, useContext } from "react";

// The message namespace of the layout editor and its monitor picker: a
// status page's, or a display's, which says "display" where the other says
// "page". Both have the same keys.
export type LayoutMessages = "StatusPageLayout" | "DisplayLayout";

export const LayoutMessagesContext = createContext<LayoutMessages>("StatusPageLayout");

export function useLayoutTranslations() {
  return useTranslations(useContext(LayoutMessagesContext));
}
