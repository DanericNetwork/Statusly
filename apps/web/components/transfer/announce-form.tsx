"use client";

import { useFormatter, useTranslations } from "next-intl";
import Link from "next/link";
import { type FormEvent, useState } from "react";
import { toast } from "sonner";

import { useSession } from "@/components/app-shell/session-context";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { errorCode } from "@/lib/api";
import { announceMove, getMove } from "@/lib/move";

// The codes announceMove can be refused with, each with its own message.
const CODES = ["url", "same_url", "identity", "not_moving"] as const;

// After the export is restored on the new server: the admin enters (or
// confirms) its URL. This server checks that the new one is the same
// instance, then tells every agent to follow the master there.
export function AnnounceForm() {
  const t = useTranslations("Move");
  const format = useFormatter();
  const { move, setMove } = useSession();
  const [url, setUrl] = useState(move.moved_to ?? "");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const announced = move.announced_at ? new Date(move.announced_at) : null;

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      setMove(await announceMove(url.trim()));
      toast.success(t("announced"));
    } catch (err) {
      const code = errorCode(err);
      const known = CODES.find((c) => c === code);
      if (known) setError(t(`announceErrors.${known}`));
      else toast.error(t("announceFailed"));
      if (code === "not_moving") setMove(await getMove().catch(() => move));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={(e) => void submit(e)} className="flex flex-col gap-3 border-t pt-4">
      <div className="flex flex-col gap-1">
        <h3 className="font-medium">{t("announceTitle")}</h3>
        {announced && move.moved_to ? (
          <p>
            {t.rich("announcedTo", {
              url: move.moved_to,
              since: format.dateTime(announced, { dateStyle: "medium", timeStyle: "short" }),
              link: (chunks) => (
                <a href={move.moved_to} className="underline underline-offset-4">
                  {chunks}
                </a>
              ),
            })}{" "}
            {t.rich("announcedAgents", {
              link: (chunks) => (
                <Link href="/admin/agents" className="underline underline-offset-4">
                  {chunks}
                </Link>
              ),
            })}
          </p>
        ) : (
          <p className="text-muted-foreground">{t("announceDescription")}</p>
        )}
        {announced ? <p className="text-muted-foreground">{t("announcedKeepRunning")}</p> : null}
      </div>
      <Field data-invalid={error ? true : undefined}>
        <FieldLabel htmlFor="announce-url">{t("announceUrl")}</FieldLabel>
        <Input
          id="announce-url"
          type="url"
          inputMode="url"
          placeholder="https://status.example.com"
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          aria-invalid={error ? true : undefined}
          required
        />
        {error ? <FieldError>{error}</FieldError> : <FieldDescription>{t("announceUrlHint")}</FieldDescription>}
      </Field>
      <div>
        <Button type="submit" disabled={busy || url.trim() === ""}>
          {announced ? t("announceAgain") : t("announce")}
        </Button>
      </div>
    </form>
  );
}
