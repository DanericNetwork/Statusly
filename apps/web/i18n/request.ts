import { cookies, headers } from "next/headers";
import { getRequestConfig } from "next-intl/server";

import { DEFAULT_LOCALE, isSelectableLocale, LOCALE_COOKIE, matchAcceptLanguage, TIME_ZONE, type Locale } from "./config";

// The locale is not in the URL. Each request uses the language cookie, else the
// browser's preferred selectable language, else Dutch.
async function requestLocale(): Promise<Locale> {
  const cookie = (await cookies()).get(LOCALE_COOKIE)?.value;
  if (isSelectableLocale(cookie)) return cookie;

  return matchAcceptLanguage((await headers()).get("accept-language")) ?? DEFAULT_LOCALE;
}

export default getRequestConfig(async () => {
  const locale = await requestLocale();

  return {
    locale,
    messages: (await import(`../messages/${locale}.json`)).default,
    timeZone: TIME_ZONE,
  };
});
