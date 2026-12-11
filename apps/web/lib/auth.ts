// Accounts and sessions: the typed client for /api/auth and the form schemas.
// Schema messages are keys under "AuthErrors" in the message files.

import { z } from "zod";

import { ApiError, request } from "./api";
import { change } from "./session";

export type Role = "admin" | "member";

export type User = {
  id: string;
  email: string;
  role: Role;
  created_at: string;
};

export type AuthOptions = {
  email_links: boolean;
  signup_open: boolean;
  // The site's name, from the site_name setting.
  site_name: string;
};

// Matches the backend's limits in internal/auth.
export const MIN_PASSWORD_LENGTH = 10;
export const MAX_PASSWORD_LENGTH = 1024;
const MAX_EMAIL_LENGTH = 254;

export const email = z
  .string()
  .trim()
  .min(1, "emailRequired")
  .max(MAX_EMAIL_LENGTH, "emailTooLong")
  .pipe(z.email("emailInvalid"));

export const newPassword = z
  .string()
  .min(MIN_PASSWORD_LENGTH, "passwordTooShort")
  .max(MAX_PASSWORD_LENGTH, "passwordTooLong");

export const signInSchema = z.object({
  email,
  password: z.string().min(1, "passwordRequired"),
});

export const signUpSchema = z.object({
  email,
  password: newPassword,
});

export const passwordChangeSchema = z
  .object({
    current_password: z.string().min(1, "passwordRequired"),
    password: newPassword,
    password_confirm: z.string(),
  })
  .refine((v) => v.password === v.password_confirm, { message: "passwordsDiffer", path: ["password_confirm"] });

export const emailOnlySchema = z.object({ email });

export const passwordResetSchema = z
  .object({
    password: newPassword,
    password_confirm: z.string(),
  })
  .refine((v) => v.password === v.password_confirm, { message: "passwordsDiffer", path: ["password_confirm"] });

export type SignIn = z.infer<typeof signInSchema>;
export type SignUp = z.infer<typeof signUpSchema>;
export type PasswordChange = z.infer<typeof passwordChangeSchema>;
export type EmailOnly = z.infer<typeof emailOnlySchema>;
export type PasswordReset = z.infer<typeof passwordResetSchema>;

// The signed-in user, or null when signed out.
export async function getMe(): Promise<User | null> {
  try {
    return (await request<{ user: User }>("GET", "/api/auth/me")).user;
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) return null;
    throw err;
  }
}

export function getOptions(): Promise<AuthOptions> {
  return request<AuthOptions>("GET", "/api/auth/options");
}

export async function signIn(input: SignIn): Promise<User> {
  return (await change<{ user: User }>("POST", "/api/auth/login", input)).user;
}

export async function signUp(input: SignUp): Promise<User> {
  return (await change<{ user: User }>("POST", "/api/auth/signup", input)).user;
}

export async function signOut(): Promise<void> {
  await change("POST", "/api/auth/logout");
}

// Ends every other session of the account; this browser gets a new one.
export async function changePassword(input: Omit<PasswordChange, "password_confirm">): Promise<User> {
  const body = { current_password: input.current_password, password: input.password };
  return (await change<{ user: User }>("POST", "/api/auth/password", body)).user;
}

// Sign-in links and password resets, offered while options.email_links is
// true. A request answers 202 whether or not the account exists.
export async function requestLoginLink(input: EmailOnly): Promise<void> {
  await change("POST", "/api/auth/login-link", input);
}

export async function signInWithLink(token: string): Promise<User> {
  return (await change<{ user: User }>("POST", "/api/auth/login-link/use", { token })).user;
}

export async function requestPasswordReset(input: EmailOnly): Promise<void> {
  await change("POST", "/api/auth/password-reset", input);
}

// Sets the new password, ends every session of the account and signs this
// browser in.
export async function resetPassword(token: string, password: string): Promise<User> {
  return (await change<{ user: User }>("POST", "/api/auth/password-reset/use", { token, password })).user;
}

// The token from a link's fragment (#token=…), or "" when there is none.
export function tokenFromHash(hash: string): string {
  return new URLSearchParams(hash.replace(/^#/, "")).get("token") ?? "";
}

// Whole minutes until a throttled sign-in may try again, from Retry-After.
export function retryAfterMinutes(err: ApiError): number {
  const seconds = Number(err.headers.get("Retry-After"));
  return Number.isFinite(seconds) && seconds > 0 ? Math.ceil(seconds / 60) : 1;
}
