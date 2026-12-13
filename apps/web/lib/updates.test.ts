import { describe, expect, it } from "vitest";

import { linkifyNotes } from "./updates";

describe("linkifyNotes", () => {
  it("links GitHub's generated notes as GitHub shows them", () => {
    const notes = [
      "## What's Changed",
      "* AAL-351: Export a full instance by @me in https://github.com/DanericNetwork/Statusly/pull/63",
      "",
      "**Full Changelog**: https://github.com/DanericNetwork/Statusly/compare/v0.1.0...v0.2.0",
    ].join("\n");
    expect(linkifyNotes(notes)).toBe(
      [
        "## What's Changed",
        "* AAL-351: Export a full instance by @me in [#63](https://github.com/DanericNetwork/Statusly/pull/63)",
        "",
        "**Full Changelog**: [v0.1.0...v0.2.0](https://github.com/DanericNetwork/Statusly/compare/v0.1.0...v0.2.0)",
      ].join("\n"),
    );
  });

  it("leaves links, autolinks and code alone, and drops trailing punctuation", () => {
    expect(linkifyNotes("See [docs](https://example.com/a) and <https://example.com/b>.")).toBe(
      "See [docs](https://example.com/a) and <https://example.com/b>.",
    );
    expect(linkifyNotes("Run `curl https://example.com/x` first.")).toBe("Run `curl https://example.com/x` first.");
    expect(linkifyNotes("Read https://example.com/docs.")).toBe("Read <https://example.com/docs>.");
    expect(linkifyNotes("(https://example.com/c)")).toBe("(<https://example.com/c>)");
  });
});
