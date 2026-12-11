"use client";

import { useTranslations } from "next-intl";
import { useCallback, useEffect, useMemo, useState } from "react";
import { toast } from "sonner";

import { SignInForm } from "@/components/auth/sign-in-form";
import { SignedOutFrame } from "@/components/auth/signed-out-frame";
import { LanguageSwitcher } from "@/components/language-switcher";
import { ThemeToggle } from "@/components/theme-toggle";
import { Button } from "@/components/ui/button";
import { Separator } from "@/components/ui/separator";
import { SIDEBAR_STORAGE_KEY, SidebarInset, SidebarProvider, SidebarTrigger } from "@/components/ui/sidebar";
import { getMe, getOptions, signOut as endSession, type User } from "@/lib/auth";
import { SIGNED_OUT_EVENT } from "@/lib/session";

import { AppSidebar } from "./app-sidebar";
import { SessionContext, type Session } from "./session-context";
import { UserMenu } from "./user-menu";

// Shown until the backend says otherwise.
const DEFAULT_SITE_NAME = "Statusly";

type State = { status: "loading" } | { status: "failed" } | { status: "signed-out" } | { status: "signed-in"; user: User };

// The frame of every signed-in page. It reads the session in the browser
// (the server never renders signed-in data) and shows the sign-in form in
// place of the page while signed out.
export function AppShell({ children }: { children: React.ReactNode }) {
  const t = useTranslations("AppShell");
  const [state, setState] = useState<State>({ status: "loading" });
  const [siteName, setSiteName] = useState(DEFAULT_SITE_NAME);

  const load = useCallback(() => {
    const me = getMe().then(
      (user) => setState(user ? { status: "signed-in", user } : { status: "signed-out" }),
      // A failed check keeps a signed-in page; it only matters at the start.
      () => setState((current) => (current.status === "signed-in" ? current : { status: "failed" })),
    );
    // The site's name is read with the session, so a change made elsewhere
    // shows up when the tab comes back.
    getOptions().then(
      (options) => setSiteName(options.site_name || DEFAULT_SITE_NAME),
      () => {}, // keeps the name it has
    );
    return me;
  }, []);

  useEffect(() => {
    // Checks again when the tab comes back, so a session ended elsewhere
    // (a password change, an admin) shows the sign-in form here too.
    function onVisible() {
      if (document.visibilityState === "visible") void load();
    }
    function onSignedOut() {
      setState({ status: "signed-out" });
    }
    void load();
    document.addEventListener("visibilitychange", onVisible);
    window.addEventListener(SIGNED_OUT_EVENT, onSignedOut);
    return () => {
      document.removeEventListener("visibilitychange", onVisible);
      window.removeEventListener(SIGNED_OUT_EVENT, onSignedOut);
    };
  }, [load]);

  const user = state.status === "signed-in" ? state.user : null;
  const session = useMemo<Session | null>(
    () =>
      user && {
        user,
        setUser: (next) => setState({ status: "signed-in", user: next }),
        signOut: async () => {
          try {
            await endSession();
            setState({ status: "signed-out" });
          } catch {
            toast.error(t("signOutFailed"));
          }
        },
        siteName,
        setSiteName,
      },
    [user, t, siteName],
  );

  if (state.status === "loading") return null;

  if (state.status === "failed") {
    return (
      <SignedOutFrame>
        <div className="flex flex-col items-center gap-4 text-center">
          <p className="text-muted-foreground">{t("unreachable")}</p>
          <Button variant="outline" onClick={() => void load()}>
            {t("retry")}
          </Button>
        </div>
      </SignedOutFrame>
    );
  }

  if (!session) {
    return (
      <SignedOutFrame>
        <SignInForm onSignedIn={(next) => setState({ status: "signed-in", user: next })} />
      </SignedOutFrame>
    );
  }

  return (
    <SessionContext value={session}>
      <SidebarProvider defaultOpen={localStorage.getItem(SIDEBAR_STORAGE_KEY) !== "false"}>
        <AppSidebar role={session.user.role} siteName={siteName} />
        <SidebarInset>
          <header className="sticky top-0 z-10 flex h-14 shrink-0 items-center gap-2 border-b bg-background/95 px-4 backdrop-blur">
            <SidebarTrigger className="-ml-1" />
            <Separator orientation="vertical" className="mr-2 data-[orientation=vertical]:h-4" />
            <div className="ml-auto flex items-center gap-2">
              <LanguageSwitcher />
              <ThemeToggle />
              <UserMenu />
            </div>
          </header>
          <div className="flex flex-1 flex-col p-4 md:p-6">{children}</div>
        </SidebarInset>
      </SidebarProvider>
    </SessionContext>
  );
}
