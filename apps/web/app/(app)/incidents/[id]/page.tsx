import type { Metadata } from "next";
import { getTranslations } from "next-intl/server";
import { Suspense } from "react";

import { IncidentTimeline } from "./incident";

// The app shell renders this page only once the browser knows the session,
// so Next.js can't check it for instant navigation.
export const instant = false;

export async function generateMetadata(): Promise<Metadata> {
  const t = await getTranslations("Incident");
  return { title: t("metaTitle") };
}

// The id is only known at request time, so it is read inside Suspense. The
// browser loads the incident itself.
export default function IncidentPage({ params }: PageProps<"/incidents/[id]">) {
  return <Suspense>{params.then(({ id }) => <IncidentTimeline id={id} />)}</Suspense>;
}
