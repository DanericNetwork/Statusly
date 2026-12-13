import type { Metadata } from "next";
import { notFound } from "next/navigation";

import { RotationScreen } from "@/components/display/rotation-screen";

import { loadRotation } from "../data";

// The page waits for the backend, so navigating to it can't be instant.
export const instant = false;

export async function generateMetadata({ params }: PageProps<"/rotation/[slug]">): Promise<Metadata> {
  const data = await loadRotation("public", (await params).slug);
  if (!data) notFound();
  return { title: { absolute: data.rotation.name }, robots: { index: false, follow: false } };
}

// A public rotation: anyone with the link sees its displays in turn, each
// as its public link would show it. Like a display, it lives outside the
// app shell and never asks anyone to sign in. proxy.ts answers 404 for a
// rotation that isn't public before this renders.
export default async function PublicRotationPage({ params }: PageProps<"/rotation/[slug]">) {
  const { slug } = await params;
  const data = await loadRotation("public", slug);
  if (!data) notFound();
  return <RotationScreen source={{ kind: "public", slug }} initial={data} />;
}
