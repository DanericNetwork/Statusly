"use client";

import { useLocale } from "next-intl";
import { useEffect } from "react";

// The root layout can't read the language cookie for <html lang> without
// blocking the whole document, so the language is set here once it's known.
export function DocumentLang() {
  const locale = useLocale();

  useEffect(() => {
    document.documentElement.lang = locale;
  }, [locale]);

  return null;
}
