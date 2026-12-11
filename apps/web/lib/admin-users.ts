// The admin users API (internal/auth, admin routes). Admins create accounts
// with a temporary password, change roles, disable accounts and set new
// temporary passwords. Reads need an admin session; writes also send the
// CSRF token.

import { z } from "zod";

import { request } from "./api";
import { email, type Role, type User } from "./auth";
import { change } from "./session";

export type AdminUser = User & {
  // When the account was disabled; null while it is active.
  disabled_at: string | null;
};

// A temporary password is in exactly one answer; the backend keeps only its
// hash.
export type WithTemporaryPassword = { user: AdminUser; temporary_password: string };

export const ROLES: readonly Role[] = ["member", "admin"];

export const newUserSchema = z.object({
  email,
  role: z.enum(["admin", "member"]),
});

export type NewUser = z.infer<typeof newUserSchema>;

export async function listUsers(): Promise<AdminUser[]> {
  return (await request<{ users: AdminUser[] }>("GET", "/api/admin/users")).users;
}

// A 409 has "code": "email_taken"; a 422 has `fields`.
export function createUser(input: NewUser): Promise<WithTemporaryPassword> {
  return change<WithTemporaryPassword>("POST", "/api/admin/users", input);
}

// Refusals for the admin's own account come back as 409 with the codes
// cannot_demote_self and cannot_disable_self.
export async function updateUser(id: AdminUser["id"], patch: { role?: Role; disabled?: boolean }): Promise<AdminUser> {
  return (await change<{ user: AdminUser }>("PATCH", `/api/admin/users/${encodeURIComponent(id)}`, patch)).user;
}

// Ends every session of the account. 409 with "code": "cannot_reset_self"
// for the admin's own account.
export function resetPassword(id: AdminUser["id"]): Promise<WithTemporaryPassword> {
  return change<WithTemporaryPassword>("POST", `/api/admin/users/${encodeURIComponent(id)}/password`);
}
