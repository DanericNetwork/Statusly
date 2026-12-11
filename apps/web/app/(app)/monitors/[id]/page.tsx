import type { Metadata } from "next";
import { getTranslations } from "next-intl/server";
import { Suspense } from "react";

import { MonitorDetail } from "./monitor-detail";

// The app shell renders this page only once the browser knows the session,
// so Next.js can't check it for instant navigation.
export const instant = false;

export async function generateMetadata(): Promise<Metadata> {
  const t = await getTranslations("Monitor");
  return { title: t("title") };
}

// The id is only known at request time, so it is read inside Suspense. The
// browser loads the monitor itself.
export default function MonitorPage({ params }: PageProps<"/monitors/[id]">) {
  return <Suspense>{params.then(({ id }) => <MonitorDetail id={id} />)}</Suspense>;
}
