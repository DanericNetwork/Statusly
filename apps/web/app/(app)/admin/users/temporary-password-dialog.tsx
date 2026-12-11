"use client";

import { CopyIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useId, useState } from "react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import type { WithTemporaryPassword } from "@/lib/admin-users";

type Props = {
  // Open while set.
  answer: WithTemporaryPassword | null;
  onClose: () => void;
};

// Shows a temporary password once, for the admin to pass on. The backend
// keeps only its hash, so closing the dialog loses it for good.
export function TemporaryPasswordDialog({ answer, onClose }: Props) {
  const t = useTranslations("Users");
  const id = useId();
  // The last answer stays while the dialog animates out.
  const [shown, setShown] = useState(answer);
  if (answer && answer !== shown) setShown(answer);

  async function copy() {
    if (!shown) return;
    try {
      await navigator.clipboard.writeText(shown.temporary_password);
      toast.success(t("copied"));
    } catch {
      toast.error(t("copyFailed"));
    }
  }

  return (
    <Dialog open={answer !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>{t("temporaryTitle")}</DialogTitle>
          <DialogDescription>{t("temporaryDescription", { email: shown?.user.email ?? "" })}</DialogDescription>
        </DialogHeader>
        <Field>
          <FieldLabel htmlFor={id}>{t("temporaryLabel")}</FieldLabel>
          <div className="flex gap-2">
            <Input
              id={id}
              readOnly
              value={shown?.temporary_password ?? ""}
              className="font-mono"
              onFocus={(e) => e.currentTarget.select()}
            />
            <Button type="button" variant="outline" onClick={() => void copy()}>
              <CopyIcon />
              {t("copy")}
            </Button>
          </div>
        </Field>
        <DialogFooter>
          <DialogClose asChild>
            <Button type="button">{t("done")}</Button>
          </DialogClose>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
