import { screen } from "@testing-library/react";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";

import { Autocomplete } from "@/components/ui/autocomplete";
import { renderWithProviders } from "@/test/render";

function Harness({ onSubmit }: { onSubmit: (value: string) => void }) {
  const [value, setValue] = useState("");
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        onSubmit(value);
      }}
    >
      <Autocomplete aria-label="Container" value={value} onValueChange={setValue} suggestions={["db", "web", "worker"]} />
    </form>
  );
}

describe("Autocomplete", () => {
  it("narrows the suggestions to what was typed, and picks one with a click", async () => {
    const { user } = renderWithProviders(<Harness onSubmit={vi.fn()} />);
    const input = screen.getByRole("combobox", { name: "Container" });

    await user.type(input, "w");
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual(["web", "worker"]);
    await user.click(screen.getByRole("option", { name: "worker" }));

    expect(input).toHaveValue("worker");
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  });

  it("picks with the arrow keys and Enter, and otherwise lets Enter submit", async () => {
    const onSubmit = vi.fn();
    const { user } = renderWithProviders(<Harness onSubmit={onSubmit} />);
    const input = screen.getByRole("combobox", { name: "Container" });

    await user.type(input, "w{ArrowDown}{ArrowDown}{Enter}");
    expect(input).toHaveValue("worker");
    expect(onSubmit).not.toHaveBeenCalled();

    await user.clear(input);
    await user.type(input, "custom{Enter}");
    expect(onSubmit).toHaveBeenCalledWith("custom");
  });
});
