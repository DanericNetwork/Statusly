import { LanguageSwitcher } from "@/components/language-switcher";
import { ThemeToggle } from "@/components/theme-toggle";

// The page around the sign-in and sign-up cards: the pickers on top, the
// card in the middle.
export function SignedOutFrame({ children }: { children: React.ReactNode }) {
  return (
    <main className="flex flex-1 flex-col">
      <header className="flex justify-end gap-2 p-4">
        <LanguageSwitcher />
        <ThemeToggle />
      </header>
      <div className="flex flex-1 items-start justify-center px-4 pt-[8vh] pb-24">
        <div className="w-full max-w-sm">{children}</div>
      </div>
    </main>
  );
}
