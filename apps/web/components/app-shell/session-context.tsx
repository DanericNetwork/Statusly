"use client";

import { createContext, useContext } from "react";

import type { User } from "@/lib/auth";
import { NOT_MOVING, type MoveState } from "@/lib/move";

export type Session = {
  user: User;
  // Replaces the user, for example after a password change.
  setUser: (user: User) => void;
  signOut: () => Promise<void>;
  // The site's name, shown in the sidebar.
  siteName: string;
  // Replaces the site's name, for example after the settings change it.
  setSiteName: (name: string) => void;
  // Whether this server is moving to a new one (move mode): writes are
  // refused, so forms are read-only.
  move: MoveState;
  // Replaces the move state, for example after an admin starts the move.
  setMove: (move: MoveState) => void;
};

export const SessionContext = createContext<Session | null>(null);

// The signed-in user. Only pages inside the app shell may call it: the shell
// shows the sign-in form instead of them while signed out.
export function useSession(): Session {
  const session = useContext(SessionContext);
  if (!session) throw new Error("useSession is used outside the app shell");
  return session;
}

// Whether this server moves to a new one; "not moving" outside the shell.
export function useMove(): MoveState {
  return useContext(SessionContext)?.move ?? NOT_MOVING;
}
