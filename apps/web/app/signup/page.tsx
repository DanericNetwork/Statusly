import type { Metadata } from "next";
import { getTranslations } from "next-intl/server";

import { SignedOutFrame } from "@/components/auth/signed-out-frame";

import { SignUp } from "./sign-up";

export async function generateMetadata(): Promise<Metadata> {
  const t = await getTranslations("SignUp");
  return { title: t("title") };
}

export default function SignUpPage() {
  return (
    <SignedOutFrame>
      <SignUp />
    </SignedOutFrame>
  );
}
