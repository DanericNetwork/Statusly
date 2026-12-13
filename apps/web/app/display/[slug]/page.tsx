import type { Metadata } from "next";
import { notFound } from "next/navigation";

import { DisplayScreen } from "@/components/display/display-screen";

import { loadScreen } from "../data";

// The page waits for the backend, so navigating to it can't be instant.
export const instant = false;

export async function generateMetadata({ params }: PageProps<"/display/[slug]">): Promise<Metadata> {
  const screen = await loadScreen("public", (await params).slug);
  if (!screen) notFound();
  return { title: { absolute: screen.display.name }, robots: { index: false, follow: false } };
}

// A public display: anyone with the link, signed in or not, sees what a
// public status page would show. It lives outside the app shell, so it
// never asks anyone to sign in. proxy.ts answers 404 for a display that
// isn't public before this renders; notFound() covers one changed since.
export default async function PublicDisplayPage({ params }: PageProps<"/display/[slug]">) {
  const { slug } = await params;
  const screen = await loadScreen("public", slug);
  if (!screen) notFound();
  return <DisplayScreen source={{ kind: "public", slug }} initial={screen} />;
}
