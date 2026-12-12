import { screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { EXPORT_URL } from "@/lib/transfer";
import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { ExportCard } from "./export-card";

const toastSuccess = vi.fn();
const toastError = vi.fn();
vi.mock("sonner", () => ({
  toast: { success: (...a: unknown[]) => toastSuccess(...a), error: (...a: unknown[]) => toastError(...a) },
}));

type Posted = { action: string; method: string; target: string; fields: Record<string, string> };

describe("ExportCard", () => {
  let posted: Posted[];

  beforeEach(() => {
    resetCsrfToken();
    posted = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response(JSON.stringify({ csrf_token: "csrf" }), { status: 200 })),
    );
    // jsdom doesn't submit forms: record what would be posted.
    vi.spyOn(HTMLFormElement.prototype, "submit").mockImplementation(function (this: HTMLFormElement) {
      const fields = Object.fromEntries([...new FormData(this).entries()].map(([k, v]) => [k, String(v)]));
      posted.push({ action: this.getAttribute("action") ?? "", method: this.method, target: this.target, fields });
    });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    toastSuccess.mockReset();
    toastError.mockReset();
  });

  it("posts the passphrase, the history choice and the CSRF token into a hidden frame", async () => {
    const { user } = renderWithProviders(<ExportCard />);
    await user.type(screen.getByLabelText("Passphrase"), "correct horse battery");
    await user.type(screen.getByLabelText("Passphrase again"), "correct horse battery");
    await user.click(screen.getByRole("button", { name: "Download export" }));

    await waitFor(() => expect(posted).toHaveLength(1));
    expect(posted[0]).toEqual({
      action: EXPORT_URL,
      method: "post",
      target: "statusly-export-download",
      fields: { passphrase: "correct horse battery", csrf_token: "csrf", history: "1" },
    });
    expect(document.querySelector('iframe[name="statusly-export-download"]')).not.toBeNull();
    expect(document.querySelector("form[target]")).toBeNull();
    expect(toastSuccess).toHaveBeenCalled();
  });

  it("leaves history out when it is unticked", async () => {
    const { user } = renderWithProviders(<ExportCard />);
    await user.type(screen.getByLabelText("Passphrase"), "correct horse battery");
    await user.type(screen.getByLabelText("Passphrase again"), "correct horse battery");
    await user.click(screen.getByRole("checkbox", { name: "Include history" }));
    await user.click(screen.getByRole("button", { name: "Download export" }));

    await waitFor(() => expect(posted).toHaveLength(1));
    expect(posted[0].fields).toEqual({ passphrase: "correct horse battery", csrf_token: "csrf" });
  });

  it("refuses a short passphrase and passphrases that differ", async () => {
    const { user } = renderWithProviders(<ExportCard />);
    await user.type(screen.getByLabelText("Passphrase"), "too short");
    await user.type(screen.getByLabelText("Passphrase again"), "something else");
    await user.click(screen.getByRole("button", { name: "Download export" }));

    expect(await screen.findByText("Use at least 12 characters.")).toBeInTheDocument();
    expect(screen.getByText("The passphrases don't match.")).toBeInTheDocument();
    expect(posted).toHaveLength(0);
  });
});
