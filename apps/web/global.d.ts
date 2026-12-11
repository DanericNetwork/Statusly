import type { Locale } from "@/i18n/config";
import type en from "@/messages/en.json";

// English is the reference: every message key is type-checked against it.
declare module "next-intl" {
  interface AppConfig {
    Locale: Locale;
    Messages: typeof en;
  }
}
