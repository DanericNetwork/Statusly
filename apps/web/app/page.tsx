import { ThemeToggle } from "@/components/theme-toggle";

// Placeholder until the app shell lands (AAL-298).
export default function Home() {
  return (
    <main className="flex flex-1 flex-col">
      <header className="flex justify-end p-4">
        <ThemeToggle />
      </header>
      <section className="flex flex-1 flex-col items-center justify-center gap-3 px-6 pb-24 text-center">
        <h1 className="font-heading text-4xl font-semibold tracking-tight">Statusly</h1>
        <p className="max-w-md text-muted-foreground">Uptime monitoring and status pages you host yourself.</p>
      </section>
    </main>
  );
}
