import type { Metadata } from "next";
import { getTranslations } from "next-intl/server";

import { SignedOutFrame } from "@/components/auth/signed-out-frame";

import { LoginLink } from "./login-link";

export async function generateMetadata(): Promise<Metadata> {
  const t = await getTranslations("LoginLink");
  return { title: t("title") };
}

export default function LoginLinkPage() {
  return (
    <SignedOutFrame>
      <LoginLink />
    </SignedOutFrame>
  );
}
