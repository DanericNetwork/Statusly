// Every language the app ships messages for. English is the reference file.
export const LOCALES = ["nl", "en", "de"] as const;

export type Locale = (typeof LOCALES)[number];

export const DEFAULT_LOCALE: Locale = "nl";

// Languages people can pick. A language is added here only once it is fully
// translated. Until then its file holds the English text for every key.
export const SELECTABLE_LOCALES: readonly Locale[] = ["nl", "en", "de"];

// Each language's name, written in that language.
export const LOCALE_NAMES: Record<Locale, string> = {
  nl: "Nederlands",
  en: "English",
  de: "Deutsch",
};

export const LOCALE_COOKIE = "NEXT_LOCALE";

export const TIME_ZONE = "Europe/Amsterdam";

export function isSelectableLocale(value: unknown): value is Locale {
  return typeof value === "string" && (SELECTABLE_LOCALES as readonly string[]).includes(value);
}

// Picks the selectable language the browser prefers most, from an
// Accept-Language header such as "de-AT,de;q=0.9,en;q=0.8". Returns undefined
// when none of them is selectable.
export function matchAcceptLanguage(header: string | null | undefined): Locale | undefined {
  if (!header) return undefined;

  const ranges = header
    .split(",")
    .map((part, index) => {
      const [tag, ...params] = part.trim().split(";");
      const q = params.map((p) => p.trim()).find((p) => p.startsWith("q="));
      const weight = q === undefined ? 1 : Number(q.slice(2));
      return { language: tag.trim().toLowerCase().split("-")[0], weight: Number.isNaN(weight) ? 0 : weight, index };
    })
    .filter((range) => range.language && range.weight > 0)
    // Higher weight first; equal weights keep the header's order.
    .sort((a, b) => b.weight - a.weight || a.index - b.index);

  return ranges.map((range) => range.language).find(isSelectableLocale);
}
