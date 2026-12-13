import type { Metadata } from "next";
import { notFound } from "next/navigation";

import { DisplayScreen } from "@/components/display/display-screen";

import { loadScreen } from "../../data";

// The page waits for the backend, so navigating to it can't be instant.
export const instant = false;

export async function generateMetadata({ params }: PageProps<"/display/t/[token]">): Promise<Metadata> {
  const screen = await loadScreen("token", (await params).token);
  if (!screen) notFound();
  return { title: { absolute: screen.display.name }, robots: { index: false, follow: false } };
}

// A display opened with a display token: the token is the only key, so
// there is no session and never a sign-in prompt. A token display may show
// internal details. proxy.ts answers 404 for an unknown or revoked token
// before this renders, and keeps the token out of the Referer header.
export default async function TokenDisplayPage({ params }: PageProps<"/display/t/[token]">) {
  const { token } = await params;
  const screen = await loadScreen("token", token);
  if (!screen) notFound();
  return <DisplayScreen source={{ kind: "token", token }} initial={screen} />;
}
