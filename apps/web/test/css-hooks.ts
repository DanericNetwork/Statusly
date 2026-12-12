import { readFileSync } from "node:fs";
import { join } from "node:path";

import { expect } from "vitest";

// The CSS hooks of a status page as docs/status-page-css.md documents them:
// the tests check the pages against the documentation, so a hook that is
// documented but missing fails them.
const DOC = readFileSync(join(import.meta.dirname, "../../../docs/status-page-css.md"), "utf8");

export type HookPlace = "bars" | "list" | "cards" | "history";

// The rows of the doc's table under the heading, as cells without their
// backticks.
function table(heading: string): string[][] {
  const section = DOC.split(/^## /m).find((s) => s.startsWith(`${heading}\n`));
  if (!section) throw new Error(`docs/status-page-css.md has no "${heading}" section`);
  return section
    .split("\n")
    .filter((line) => line.startsWith("| "))
    .slice(2)
    .map((line) =>
      line
        .slice(1, -1)
        .split("|")
        .map((cell) => cell.trim().replaceAll("`", "")),
    );
}

// Each documented class with where it appears.
export const HOOK_CLASSES = table("Classes").map(([name, on]) => ({
  name,
  on: on.split(", ") as HookPlace[],
}));

// Each documented theme variable.
export const THEME_VARIABLES = table("Theme variables").map(([name]) => name);

// Each documented attribute, with the classes it is on and its values.
export const STATE_ATTRIBUTES = table("State attributes").map(([name, on, values]) => ({
  name,
  on: on.split(", ").map((c) => c.slice(1)),
  // The values are the words before any explanation in brackets.
  values: values.split(", ").map((v) => v.split(" ")[0]),
}));

// Checks that the roots together hold every documented class that appears
// at place (some show only in some states, hence several roots), and that
// the documented attributes have documented values wherever they are.
export function expectDocumentedHooks(roots: Element[], place: HookPlace) {
  const missing = HOOK_CLASSES.filter(
    (hook) => hook.on.includes(place) && !roots.some((root) => root.querySelector(`.${hook.name}`)),
  ).map((hook) => hook.name);
  expect(missing, `documented hooks missing on ${place}`).toEqual([]);

  for (const attribute of STATE_ATTRIBUTES) {
    for (const cls of attribute.on) {
      for (const el of roots.flatMap((root) => [...root.querySelectorAll(`.${cls}`)])) {
        expect(attribute.values, `${attribute.name} of .${cls}`).toContain(el.getAttribute(attribute.name));
      }
    }
  }
}
