import { LanguageSwitcher } from "@/components/language-switcher";
import { Logo } from "@/components/logo";
import { ThemeToggle } from "@/components/theme-toggle";

// The page around the sign-in and sign-up cards and the setup wizard: a bar
// with the mark and the pickers on top, the content on the dotted canvas in
// the middle. The wizard is wide.
export function SignedOutFrame({ children, wide = false }: { children: React.ReactNode; wide?: boolean }) {
  return (
    <main className="dot-canvas flex flex-1 flex-col">
      <header className="flex h-14 items-center gap-2 border-b bg-sidebar/95 px-4">
        <Logo className="size-5 text-foreground" />
        <div className="ml-auto flex items-center gap-1.5">
          <LanguageSwitcher />
          <ThemeToggle />
        </div>
      </header>
      <div className={`flex flex-1 items-start justify-center px-4 pb-24 ${wide ? "pt-[5vh]" : "pt-[10vh]"}`}>
        <div className={`w-full ${wide ? "max-w-2xl" : "max-w-sm"}`}>{children}</div>
      </div>
    </main>
  );
}
