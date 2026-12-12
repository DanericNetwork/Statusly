import { describe, expect, it } from "vitest";

import { scopedPreviewCss } from "./preview-css";

describe("scopedPreviewCss", () => {
  it("keeps every rule inside the preview's scope", () => {
    const out = scopedPreviewCss(".sl-page { --sl-accent: #e11d48; } @media (min-width: 40rem) { .sl-title { font-size: 2rem; } }");
    expect(out).toMatch(/^@scope \(\[data-sl-preview\]\) \{\n/);
    expect(out).toContain("--sl-accent: #e11d48");
    expect(out).toContain("@media (min-width: 40rem)");
    expect(out.trimEnd().endsWith("}")).toBe(true);
  });

  it("can't be broken out of with a stray brace", () => {
    const out = scopedPreviewCss(".sl-title { color: red; } } body { display: none; }");
    // Everything after the scope's opening is a rule the browser parsed;
    // the stray brace and what it tried to reach are gone.
    expect(out).not.toMatch(/^body/m);
    const opened = out.indexOf("@scope");
    expect(out.slice(0, opened)).toBe("");
    expect(out.match(/\{/g)?.length).toBe(out.match(/\}/g)?.length);
  });

  it("keeps https imports first and drops others, and leaves @font-face and @keyframes global", () => {
    const out = scopedPreviewCss(
      [
        '@import url("https://fonts.googleapis.com/css2?family=Inter");',
        '@import "http://insecure.example/x.css";',
        "@font-face { font-family: Brand; src: url(/brand.woff2); }",
        "@keyframes pulse { from { opacity: 0.5; } }",
        ".sl-page { font-family: Inter; }",
      ].join("\n"),
    );
    const lines = out.split("\n");
    expect(lines[0]).toBe('@import url("https://fonts.googleapis.com/css2?family=Inter");');
    expect(out).not.toContain("insecure.example");
    expect(out.indexOf("@font-face")).toBeLessThan(out.indexOf("@scope"));
    expect(out.indexOf("@keyframes")).toBeLessThan(out.indexOf("@scope"));
    expect(out.indexOf("font-family: Inter")).toBeGreaterThan(out.indexOf("@scope"));
  });

  it("is empty without CSS", () => {
    expect(scopedPreviewCss("  \n")).toBe("");
  });
});
