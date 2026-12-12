"use client";

import { TruckIcon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";
import Link from "next/link";
import { useEffect } from "react";

import type { MoveState } from "@/lib/move";

// Marks a form that still works during a move, such as the final export.
export const MOVE_ALLOWED_ATTR = "data-move-allowed";

const FROZEN_ATTR = "data-move-frozen";

// Shown above every signed-in page while this server moves to a new one.
export function MoveBanner({ move, isAdmin }: { move: MoveState; isAdmin: boolean }) {
  const t = useTranslations("Move");
  const format = useFormatter();
  if (!move.moving) return null;
  return (
    <div role="status" className="flex items-start gap-3 border-b border-warning/40 bg-warning/10 px-4 py-3 text-sm md:px-8">
      <TruckIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-warning" />
      {move.same_url ? (
        <p>
          <span className="font-medium">{t("bannerSameUrl")}</span> {t("bannerSameUrlBody")}{" "}
          {isAdmin ? (
            <Link href="/admin/transfer" className="font-medium underline underline-offset-4">
              {t("bannerLink")}
            </Link>
          ) : null}
        </p>
      ) : move.moved_to ? (
        <p>
          <span className="font-medium">
            {t.rich("bannerMoved", {
              url: move.moved_to,
              link: (chunks) => (
                <a href={move.moved_to} className="underline underline-offset-4">
                  {chunks}
                </a>
              ),
            })}
          </span>{" "}
          {t("bannerMovedBody")}{" "}
          {isAdmin ? (
            <Link href="/admin/transfer" className="font-medium underline underline-offset-4">
              {t("bannerLink")}
            </Link>
          ) : null}
        </p>
      ) : (
      <p>
        <span className="font-medium">{t("bannerTitle")}</span>{" "}
        {move.since ? t("bannerSince", { since: format.dateTime(new Date(move.since), { dateStyle: "medium", timeStyle: "short" }) }) : null}{" "}
        {t("bannerBody")}{" "}
        {isAdmin ? (
          <Link href="/admin/transfer" className="font-medium underline underline-offset-4">
            {t("bannerLink")}
          </Link>
        ) : null}
      </p>
      )}
    </div>
  );
}

// Makes every form on the page read-only while active: forms are made
// inert (no typing, no submitting) and dimmed. Forms marked with
// data-move-allowed stay usable. Dialogs open later are caught too.
export function useFreezeForms(active: boolean) {
  useEffect(() => {
    if (!active) return;
    function freeze() {
      for (const form of document.querySelectorAll<HTMLFormElement>(`form:not([${MOVE_ALLOWED_ATTR}]):not([${FROZEN_ATTR}])`)) {
        form.setAttribute("inert", "");
        form.setAttribute(FROZEN_ATTR, "");
      }
    }
    freeze();
    const observer = new MutationObserver(freeze);
    observer.observe(document.body, { childList: true, subtree: true });
    return () => {
      observer.disconnect();
      for (const form of document.querySelectorAll<HTMLFormElement>(`form[${FROZEN_ATTR}]`)) {
        form.removeAttribute("inert");
        form.removeAttribute(FROZEN_ATTR);
      }
    };
  }, [active]);
}
