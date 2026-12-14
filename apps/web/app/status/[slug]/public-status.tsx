"use client";

import { useRouter } from "next/navigation";
import { useFormatter, useTranslations } from "next-intl";
import { useEffect, useRef, useState } from "react";

import { LanguageSwitcher } from "@/components/language-switcher";
import { StatusPageView } from "@/components/public-status/status-page-view";
import { ApiError } from "@/lib/api";
import { fetchPublishedStatusPage, type PublishedStatusPage } from "@/lib/public-status";

import { EditLink } from "./edit-link";

// How often the page reads its data again. The backend lets browsers keep
// an answer as long.
const REFRESH_MS = 30_000;

// A published page as the server rendered it, kept up to date in the
// browser. A hidden tab doesn't refresh, and catches up once shown. A
// failed refresh keeps what the page shows; a page taken down meanwhile
// (404) is rendered again by the server, which then shows it as not found,
// and so is a page that now needs a password (401), which then shows its
// lock screen.
export function PublicStatus({ slug, initial, fetchedAt }: { slug: string; initial: PublishedStatusPage; fetchedAt: string }) {
  const t = useTranslations("PublicStatus");
  const format = useFormatter();
  const router = useRouter();
  const [data, setData] = useState({ page: initial, at: fetchedAt });
  const last = useRef(Date.parse(fetchedAt));

  // The server renders the page again on a change of language: take its
  // newer data.
  const [rendered, setRendered] = useState(fetchedAt);
  if (rendered !== fetchedAt) {
    setRendered(fetchedAt);
    setData({ page: initial, at: fetchedAt });
  }

  useEffect(() => {
    last.current = Date.parse(fetchedAt);
  }, [fetchedAt]);

  useEffect(() => {
    let active = true;
    async function refresh() {
      if (document.hidden) return;
      last.current = Date.now();
      try {
        const page = await fetchPublishedStatusPage(slug);
        if (active) setData({ page, at: new Date().toISOString() });
      } catch (err) {
        if (active && err instanceof ApiError && (err.status === 404 || err.status === 401)) router.refresh();
      }
    }
    function onVisible() {
      if (!document.hidden && Date.now() - last.current >= REFRESH_MS) void refresh();
    }
    const timer = setInterval(() => void refresh(), REFRESH_MS);
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      active = false;
      clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [slug, router]);

  return (
    <main className="flex flex-1 flex-col">
      <StatusPageView
        page={data.page}
        className="flex-1"
        historyHref={`/status/${encodeURIComponent(slug)}/history`}
        toolbar={
          <>
            <EditLink slug={slug} />
            <p className="font-mono text-xs text-muted-foreground">
              {t("updated", { time: format.dateTime(new Date(data.at), { timeStyle: "short" }) })}
            </p>
            <LanguageSwitcher />
          </>
        }
      />
    </main>
  );
}
