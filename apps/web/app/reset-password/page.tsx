import type { Metadata } from "next";
import { getTranslations } from "next-intl/server";

import { SignedOutFrame } from "@/components/auth/signed-out-frame";

import { ResetPassword } from "./reset-password";

export async function generateMetadata(): Promise<Metadata> {
  const t = await getTranslations("PasswordReset");
  return { title: t("title") };
}

export default function ResetPasswordPage() {
  return (
    <SignedOutFrame>
      <ResetPassword />
    </SignedOutFrame>
  );
}
