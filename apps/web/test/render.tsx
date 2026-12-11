import { render, type RenderOptions } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { NextIntlClientProvider } from "next-intl";

import { ThemeProvider } from "@/components/theme-provider";
import { TooltipProvider } from "@/components/ui/tooltip";
import { TIME_ZONE } from "@/i18n/config";
import en from "@/messages/en.json";

function Providers({ children }: { children: React.ReactNode }) {
  return (
    <ThemeProvider>
      <TooltipProvider>
        <NextIntlClientProvider locale="en" messages={en} timeZone={TIME_ZONE}>
          {children}
        </NextIntlClientProvider>
      </TooltipProvider>
    </ThemeProvider>
  );
}

// Renders a component inside the same providers as the root layout, in
// English, and returns a userEvent instance with it.
export function renderWithProviders(ui: React.ReactElement, options?: Omit<RenderOptions, "wrapper">) {
  return { user: userEvent.setup(), ...render(ui, { wrapper: Providers, ...options }) };
}
