"use client";

import { ArrowLeftIcon } from "lucide-react";
import Link from "next/link";
import { useTranslations } from "next-intl";

import { LanguageSwitcher } from "@/components/language-switcher";
import { IncidentCard, MaintenanceCard } from "@/components/public-status/notices";
import { StatusPageFrame } from "@/components/public-status/status-page-view";
import type { PublicHistory, PublishedStatusPage } from "@/lib/public-status";

import { EditLink } from "../edit-link";

const LINK = "text-sm text-muted-foreground underline-offset-4 hover:text-foreground hover:underline";

// A page of the history in the status page's own looks: what ended in the
// last 90 days, the latest first, with links to the newer and older pages.
export function StatusHistory({ slug, page, history }: { slug: string; page: PublishedStatusPage; history: PublicHistory }) {
  const t = useTranslations("PublicStatus");
  const base = `/status/${encodeURIComponent(slug)}`;
  const pageHref = (n: number) => (n === 1 ? `${base}/history` : `${base}/history?page=${n}`);

  return (
    <main className="flex flex-1 flex-col">
      <StatusPageFrame page={page} className="sl-history-page flex-1"
        toolbar={
          <>
            <EditLink slug={slug} />
            <LanguageSwitcher />
          </>
        }
      >
        <div className="sl-history-header flex flex-col gap-2">
          <Link href={base} className={`sl-history-back inline-flex items-center gap-1.5 self-start ${LINK}`}>
            <ArrowLeftIcon className="size-3.5" aria-hidden />
            {t("historyBack")}
          </Link>
          <h2 className="sl-history-title font-heading text-lg font-medium">{t("historyTitle")}</h2>
          <p className="text-sm text-muted-foreground">{t("historyDescription")}</p>
        </div>

        {history.items.length === 0 ? (
          <p className="sl-empty text-center text-sm text-muted-foreground">{t("historyEmpty")}</p>
        ) : (
          <div className="sl-history-items flex flex-col gap-3">
            {history.items.map((item, i) =>
              "incident" in item ? (
                <IncidentCard key={i} incident={item.incident} past />
              ) : (
                <MaintenanceCard key={i} maintenance={item.maintenance} past />
              ),
            )}
          </div>
        )}

        {history.pages > 1 && (
          <nav aria-label={t("historyPages")} className="sl-history-pages grid grid-cols-3 items-center">
            <span>
              {history.page > 1 && (
                <Link href={pageHref(history.page - 1)} className={LINK}>
                  {t("historyNewer")}
                </Link>
              )}
            </span>
            <span className="text-center font-mono text-xs text-muted-foreground">
              {t("historyPage", { page: history.page, pages: history.pages })}
            </span>
            <span className="text-right">
              {history.page < history.pages && (
                <Link href={pageHref(history.page + 1)} className={LINK}>
                  {t("historyOlder")}
                </Link>
              )}
            </span>
          </nav>
        )}
      </StatusPageFrame>
    </main>
  );
}
