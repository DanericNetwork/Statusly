import type { Metadata } from "next";
import { getTranslations } from "next-intl/server";
import { Suspense } from "react";

import { AdminOnly } from "@/components/app-shell/admin-only";

import { DisplayEditor } from "./editor";

// The app shell renders this page only once the browser knows the session,
// so Next.js can't check it for instant navigation.
export const instant = false;

export async function generateMetadata(): Promise<Metadata> {
  const t = await getTranslations("DisplayEditor");
  return { title: t("metaTitle") };
}

// Admins only; the backend checks the role again on every call. The id is
// only known at request time, so it is read inside Suspense.
export default function DisplayEditorPage({ params }: PageProps<"/admin/displays/[id]">) {
  return (
    <AdminOnly>
      <Suspense>{params.then(({ id }) => <DisplayEditor id={id} />)}</Suspense>
    </AdminOnly>
  );
}
