import { LanguageSwitcher } from "@/components/language-switcher";
import { ThemeToggle } from "@/components/theme-toggle";

// The page around the sign-in and sign-up cards and the setup wizard: the
// pickers on top, the content in the middle. The wizard is wide.
export function SignedOutFrame({ children, wide = false }: { children: React.ReactNode; wide?: boolean }) {
  return (
    <main className="flex flex-1 flex-col">
      <header className="flex justify-end gap-2 p-4">
        <LanguageSwitcher />
        <ThemeToggle />
      </header>
      <div className={`flex flex-1 items-start justify-center px-4 pb-24 ${wide ? "pt-[4vh]" : "pt-[8vh]"}`}>
        <div className={`w-full ${wide ? "max-w-2xl" : "max-w-sm"}`}>{children}</div>
      </div>
    </main>
  );
}
