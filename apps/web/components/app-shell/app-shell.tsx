"use client";

import { useTranslations } from "next-intl";
import { useCallback, useEffect, useMemo, useState } from "react";
import { toast } from "sonner";

import { SignInForm } from "@/components/auth/sign-in-form";
import { SignedOutFrame } from "@/components/auth/signed-out-frame";
import { LanguageSwitcher } from "@/components/language-switcher";
import { ThemeToggle } from "@/components/theme-toggle";
import { Button } from "@/components/ui/button";
import { SIDEBAR_STORAGE_KEY, SidebarInset, SidebarProvider, SidebarTrigger } from "@/components/ui/sidebar";
import { getMe, getOptions, signOut as endSession, type User } from "@/lib/auth";
import { getMove, MOVING_EVENT, NOT_MOVING, type MoveState } from "@/lib/move";
import { registerServiceWorker } from "@/lib/push";
import { SIGNED_OUT_EVENT } from "@/lib/session";

import { AppSidebar } from "./app-sidebar";
import { MoveBanner, useFreezeForms } from "./move-banner";
import { SessionContext, type Session } from "./session-context";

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
  const [move, setMove] = useState<MoveState>(NOT_MOVING);

  const loadMove = useCallback(() => {
    getMove().then(setMove, () => {}); // keeps the state it has
  }, []);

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
    // Whether the server moves is read with the session too, so a move
    // started elsewhere shows when the tab comes back.
    loadMove();
    return me;
  }, [loadMove]);

  // The service worker shows push notifications (see public/sw.js).
  useEffect(registerServiceWorker, []);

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
    // A write refused because the server moves: show it at once.
    window.addEventListener(MOVING_EVENT, loadMove);
    return () => {
      document.removeEventListener("visibilitychange", onVisible);
      window.removeEventListener(SIGNED_OUT_EVENT, onSignedOut);
      window.removeEventListener(MOVING_EVENT, loadMove);
    };
  }, [load, loadMove]);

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
        move,
        setMove,
      },
    [user, t, siteName, move],
  );

  // Only signed-in pages are frozen; the sign-in form keeps working.
  useFreezeForms(user !== null && move.moving);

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
        <SidebarInset className="dot-canvas">
          <header className="sticky top-0 z-10 flex h-14 shrink-0 items-center gap-2 border-b bg-sidebar/95 px-4 backdrop-blur">
            <SidebarTrigger className="-ml-1" />
            <div className="ml-auto flex items-center gap-1.5">
              <LanguageSwitcher />
              <ThemeToggle />
            </div>
          </header>
          <MoveBanner move={move} isAdmin={session.user.role === "admin"} />
          <div className="flex flex-1 flex-col px-4 py-6 md:px-8 md:py-8">{children}</div>
        </SidebarInset>
      </SidebarProvider>
    </SessionContext>
  );
}
