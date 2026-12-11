import { describe, expect, it } from "vitest";

import { isSelectableLocale, matchAcceptLanguage } from "./config";

describe("matchAcceptLanguage", () => {
  it.each([
    ["en-US,en;q=0.9", "en"],
    ["fr-FR,fr;q=0.9,de;q=0.8,en;q=0.7", "de"],
    ["en;q=0.5,nl;q=0.8", "nl"],
    ["de-AT", "de"],
    ["en, nl", "en"],
    ["NL-be", "nl"],
  ])("picks the best selectable language from %j", (header, expected) => {
    expect(matchAcceptLanguage(header)).toBe(expected);
  });

  it.each([null, "", "fr-FR,fr;q=0.9", "*", "en;q=0"])("returns undefined for %j", (header) => {
    expect(matchAcceptLanguage(header)).toBeUndefined();
  });
});

describe("isSelectableLocale", () => {
  it("accepts selectable languages only", () => {
    expect(isSelectableLocale("nl")).toBe(true);
    expect(isSelectableLocale("fr")).toBe(false);
    expect(isSelectableLocale(undefined)).toBe(false);
  });
});
