import { parse } from "@formatjs/icu-messageformat-parser";
import { describe, expect, it } from "vitest";

import de from "@/messages/de.json";
import en from "@/messages/en.json";
import nl from "@/messages/nl.json";
import { LOCALES, type Locale } from "./config";

const messages: Record<Locale, unknown> = { nl, en, de };

// Flattens nested messages to { "Group.key": "text" }.
function flatten(tree: unknown, prefix = ""): Record<string, unknown> {
  if (typeof tree !== "object" || tree === null) return { [prefix]: tree };
  return Object.entries(tree).reduce<Record<string, unknown>>(
    (flat, [key, value]) => ({ ...flat, ...flatten(value, prefix ? `${prefix}.${key}` : key) }),
    {},
  );
}

const flat = Object.fromEntries(LOCALES.map((locale) => [locale, flatten(messages[locale])])) as Record<
  Locale,
  Record<string, unknown>
>;
const referenceKeys = Object.keys(flat.en).sort();

describe("message files", () => {
  it.each(LOCALES)("%s has exactly the same keys as en", (locale) => {
    expect(Object.keys(flat[locale]).sort()).toEqual(referenceKeys);
  });

  it.each(LOCALES)("%s has only valid ICU messages", (locale) => {
    for (const [key, message] of Object.entries(flat[locale])) {
      expect(typeof message, `${locale}: ${key} is not a string`).toBe("string");
      expect(() => parse(message as string), `${locale}: ${key} is not valid ICU`).not.toThrow();
    }
  });

  it("has no Dutch message still identical to the English one", () => {
    const untranslated = referenceKeys.filter((key) => flat.nl[key] === flat.en[key]);
    expect(untranslated).toEqual([]);
  });
});
