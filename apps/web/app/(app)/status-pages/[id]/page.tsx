import type { Metadata } from "next";
import { getTranslations } from "next-intl/server";
import { Suspense } from "react";

import { StatusPageEditor } from "./editor";

// The app shell renders this page only once the browser knows the session,
// so Next.js can't check it for instant navigation.
export const instant = false;

export async function generateMetadata(): Promise<Metadata> {
  const t = await getTranslations("StatusPageEditor");
  return { title: t("metaTitle") };
}

// The id is only known at request time, so it is read inside Suspense. The
// browser loads the page itself.
export default function StatusPageEditorPage({ params }: PageProps<"/status-pages/[id]">) {
  return <Suspense>{params.then(({ id }) => <StatusPageEditor id={id} />)}</Suspense>;
}
