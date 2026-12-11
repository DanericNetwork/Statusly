import type { Metadata } from "next";
import { getTranslations } from "next-intl/server";

import { SignedOutFrame } from "@/components/auth/signed-out-frame";
import { SetupWizard } from "@/components/setup/setup-wizard";

export async function generateMetadata(): Promise<Metadata> {
  const t = await getTranslations("Setup");
  return { title: t("title"), robots: { index: false, follow: false } };
}

// Open only until setup is finished: proxy.ts sends every other page here
// until then, and answers 404 here afterwards.
export default function SetupPage() {
  return (
    <SignedOutFrame wide>
      <SetupWizard />
    </SignedOutFrame>
  );
}
