import { screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { renderWithProviders } from "@/test/render";
import { ThemeToggle } from "./theme-toggle";

describe("ThemeToggle", () => {
  it("switches to dark and stores the choice in localStorage", async () => {
    const { user } = renderWithProviders(<ThemeToggle />);

    await user.click(screen.getByRole("button", { name: "Theme" }));
    await user.click(await screen.findByRole("menuitemradio", { name: "Dark" }));

    await waitFor(() => expect(document.documentElement).toHaveClass("dark"));
    expect(localStorage.getItem("theme")).toBe("dark");
  });

  it("marks the current theme as checked", async () => {
    localStorage.setItem("theme", "light");
    const { user } = renderWithProviders(<ThemeToggle />);

    await user.click(screen.getByRole("button", { name: "Theme" }));

    expect(await screen.findByRole("menuitemradio", { name: "Light" })).toBeChecked();
    expect(screen.getByRole("menuitemradio", { name: "System" })).not.toBeChecked();
  });
});
