// The editor's preview applies the page's custom CSS as it is typed. The
// preview sits inside the app, so the CSS is first parsed by the browser
// and written out again rule by rule, inside an @scope of the preview: a
// stray brace can't end the scope, and no rule reaches the app around it.
// Rules that can't be scoped (@font-face, @keyframes, @property) stay
// global; their names are all they add. The https @imports go first, as
// they must. Without the browser's CSS parser (CSSStyleSheet.replaceSync),
// the preview shows no custom CSS rather than CSS it couldn't contain.

const IMPORT_PATTERN = /@import\s*(?:url\(\s*)?(?:"([^"]*)"|'([^']*)'|([^\s"');]*))[^;]*;?/gi;

// The attribute on the preview's element that the CSS is scoped to.
export const PREVIEW_SCOPE_ATTRIBUTE = "data-sl-preview";

const GLOBAL_RULES = ["CSSFontFaceRule", "CSSKeyframesRule", "CSSPropertyRule"] as const;

function isGlobal(rule: CSSRule): boolean {
  return GLOBAL_RULES.some((name) => {
    const type = (globalThis as unknown as Record<string, unknown>)[name];
    return typeof type === "function" && rule instanceof (type as new () => CSSRule);
  });
}

export function scopedPreviewCss(css: string): string {
  if (!css.trim() || typeof CSSStyleSheet === "undefined") return "";
  const sheet = new CSSStyleSheet();
  if (typeof sheet.replaceSync !== "function") return "";
  // replaceSync drops @import rules; they come back below, https only.
  const imports = [...css.matchAll(IMPORT_PATTERN)]
    .filter((m) => (m[1] ?? m[2] ?? m[3] ?? "").toLowerCase().startsWith("https://"))
    .map((m) => `@import url(${JSON.stringify(m[1] ?? m[2] ?? m[3])});`);
  try {
    sheet.replaceSync(css.replace(IMPORT_PATTERN, ""));
  } catch {
    return "";
  }
  const global: string[] = [];
  const scoped: string[] = [];
  for (const rule of Array.from(sheet.cssRules)) {
    (isGlobal(rule) ? global : scoped).push(rule.cssText);
  }
  return [...imports, ...global, `@scope ([${PREVIEW_SCOPE_ATTRIBUTE}]) {`, ...scoped, "}"].join("\n");
}
