import { screen } from "@testing-library/react";
import type { UserEvent } from "@testing-library/user-event";

// Opens a select or combobox and picks the option with that name. The list
// is in a portal, so it is looked up on the whole page.
export async function pickOption(user: UserEvent, trigger: HTMLElement, name: string | RegExp) {
  await user.click(trigger);
  await user.click(await screen.findByRole("option", { name }));
}

// Opens a select or combobox and returns the names of its options, then
// closes it again. With until, waits for that option to be listed first,
// such as one whose name loads.
export async function optionNames(user: UserEvent, trigger: HTMLElement, until?: string) {
  await user.click(trigger);
  if (until) await screen.findByRole("option", { name: until });
  const names = (await screen.findAllByRole("option")).map((o) => o.textContent);
  await user.keyboard("{Escape}");
  return names;
}
