"use client";

import { createContext, useContext } from "react";

import type { User } from "@/lib/auth";

export type Session = {
  user: User;
  // Replaces the user, for example after a password change.
  setUser: (user: User) => void;
  signOut: () => Promise<void>;
  // The site's name, shown in the sidebar.
  siteName: string;
  // Replaces the site's name, for example after the settings change it.
  setSiteName: (name: string) => void;
};

export const SessionContext = createContext<Session | null>(null);

// The signed-in user. Only pages inside the app shell may call it: the shell
// shows the sign-in form instead of them while signed out.
export function useSession(): Session {
  const session = useContext(SessionContext);
  if (!session) throw new Error("useSession is used outside the app shell");
  return session;
}
