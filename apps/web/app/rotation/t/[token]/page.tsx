import type { Metadata } from "next";
import { notFound } from "next/navigation";

import { RotationScreen } from "@/components/display/rotation-screen";

import { loadRotation } from "../../data";

// The page waits for the backend, so navigating to it can't be instant.
export const instant = false;

export async function generateMetadata({ params }: PageProps<"/rotation/t/[token]">): Promise<Metadata> {
  const data = await loadRotation("token", (await params).token);
  if (!data) notFound();
  return { title: { absolute: data.rotation.name }, robots: { index: false, follow: false } };
}

// A rotation opened with a rotation token, the only key: no session and
// never a sign-in prompt. proxy.ts answers 404 for an unknown or revoked
// token before this renders, and keeps the token out of the Referer header.
export default async function TokenRotationPage({ params }: PageProps<"/rotation/t/[token]">) {
  const { token } = await params;
  const data = await loadRotation("token", token);
  if (!data) notFound();
  return <RotationScreen source={{ kind: "token", token }} initial={data} />;
}
