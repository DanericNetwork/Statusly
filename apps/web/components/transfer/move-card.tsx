"use client";

import { useFormatter, useTranslations } from "next-intl";
import { useState } from "react";
import { toast } from "sonner";

import { useSession } from "@/components/app-shell/session-context";
import { AnnounceForm } from "@/components/transfer/announce-form";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { errorCode } from "@/lib/api";
import { cancelMove, getMove, startMove } from "@/lib/move";

// Move mode: freezes this server before the final export, so nothing
// written after it is lost. Cancelling it resumes everything here.
export function MoveCard() {
  const t = useTranslations("Move");
  const format = useFormatter();
  const { move, setMove } = useSession();
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [busy, setBusy] = useState(false);

  async function run(action: () => Promise<typeof move>, done: string, failed: string) {
    setBusy(true);
    try {
      setMove(await action());
      toast.success(done);
    } catch (err) {
      // Another admin got there first: show where things stand.
      const code = errorCode(err);
      if (code === "already_moving" || code === "not_moving") setMove(await getMove().catch(() => move));
      else toast.error(failed);
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card className="max-w-2xl">
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          {t("title")}
          {move.moving ? (
            <Badge variant="outline" className="border-warning/30 bg-warning/10 text-warning">
              {t("active")}
            </Badge>
          ) : null}
        </CardTitle>
        <CardDescription>{t("description")}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4 text-sm">
        {move.moving ? (
          <>
            {/* Once announced, the form below names the new server. */}
            {move.same_url ? (
              <div className="flex flex-col gap-1">
                <p className="font-medium">{t("sameUrl")}</p>
                <p>{t("sameUrlBody")}</p>
              </div>
            ) : move.moved_to && !move.announced_at ? (
              <p className="font-medium">
                {t.rich("movedTo", {
                  url: move.moved_to,
                  link: (chunks) => (
                    <a href={move.moved_to} className="underline underline-offset-4">
                      {chunks}
                    </a>
                  ),
                })}
              </p>
            ) : null}
            <p>
              {move.since
                ? t("activeSince", { since: format.dateTime(new Date(move.since), { dateStyle: "medium", timeStyle: "short" }) })
                : null}{" "}
              {t("activeBody")}
            </p>
            <div>
              <Button variant="outline" disabled={busy} onClick={() => void run(cancelMove, t("cancelled"), t("cancelFailed"))}>
                {t("cancel")}
              </Button>
            </div>
            {/* Same domain: agents follow the DNS, there is nothing to announce. */}
            {move.same_url ? null : <AnnounceForm />}
          </>
        ) : (
          <>
            <ul className="list-disc space-y-1 pl-5 text-muted-foreground">
              <li>{t("effectWrites")}</li>
              <li>{t("effectAgents")}</li>
              <li>{t("effectMaster")}</li>
              <li>{t("effectPublic")}</li>
            </ul>
            <div>
              <Button variant="destructive" disabled={busy} onClick={() => setConfirmOpen(true)}>
                {t("start")}
              </Button>
            </div>
          </>
        )}
      </CardContent>
      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("confirmTitle")}</AlertDialogTitle>
            <AlertDialogDescription>{t("confirmDescription")}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("confirmCancel")}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void run(startMove, t("started"), t("startFailed"))}>
              {t("confirmStart")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  );
}
