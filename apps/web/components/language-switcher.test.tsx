import { screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";
import { LanguageSwitcher } from "./language-switcher";

const refresh = vi.fn();
vi.mock("next/navigation", () => ({ useRouter: () => ({ refresh }) }));

// Pretend German isn't fully translated yet.
vi.mock("@/i18n/config", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/i18n/config")>()),
  SELECTABLE_LOCALES: ["nl", "en"],
}));

afterEach(() => {
  refresh.mockClear();
  document.cookie = "NEXT_LOCALE=; max-age=0; path=/";
});

describe("LanguageSwitcher", () => {
  it("lists only selectable languages, in their own names, with the current one checked", async () => {
    const { user } = renderWithProviders(<LanguageSwitcher />);

    await user.click(screen.getByRole("button", { name: "Language" }));

    const items = await screen.findAllByRole("menuitemradio");
    expect(items.map((item) => item.textContent)).toEqual(["Nederlands", "English"]);
    expect(screen.getByRole("menuitemradio", { name: "English" })).toBeChecked();
  });

  it("stores the choice in the cookie and refreshes the page", async () => {
    const { user } = renderWithProviders(<LanguageSwitcher />);

    await user.click(screen.getByRole("button", { name: "Language" }));
    await user.click(await screen.findByRole("menuitemradio", { name: "Nederlands" }));

    expect(document.cookie).toContain("NEXT_LOCALE=nl");
    await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
  });

  it("does nothing when the current language is picked again", async () => {
    const { user } = renderWithProviders(<LanguageSwitcher />);

    await user.click(screen.getByRole("button", { name: "Language" }));
    await user.click(await screen.findByRole("menuitemradio", { name: "English" }));

    expect(document.cookie).not.toContain("NEXT_LOCALE");
    expect(refresh).not.toHaveBeenCalled();
  });
});
