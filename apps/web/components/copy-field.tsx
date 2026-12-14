"use client";

import { CopyIcon, ExternalLinkIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useId } from "react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";

function absolute(path: string): string {
  return typeof window === "undefined" ? path : `${window.location.origin}${path}`;
}

// A link of this site to copy or open, such as a screen link or a status
// page's share link. path is the link's path; the field shows it in full.
export function CopyField({ label, path }: { label: string; path: string }) {
  const t = useTranslations("CopyField");
  const id = useId();
  const url = absolute(path);

  async function copy() {
    try {
      await navigator.clipboard.writeText(url);
      toast.success(t("copied"));
    } catch {
      toast.error(t("copyFailed"));
    }
  }

  return (
    <Field>
      <FieldLabel htmlFor={id} className="sr-only">
        {label}
      </FieldLabel>
      <div className="flex items-start gap-2">
        <Input id={id} readOnly value={url} className="font-mono text-xs" onFocus={(e) => e.currentTarget.select()} />
        <Button type="button" variant="outline" size="icon" aria-label={t("copy", { what: label })} onClick={() => void copy()}>
          <CopyIcon />
        </Button>
        <Button type="button" variant="outline" size="icon" aria-label={t("open", { what: label })} asChild>
          <a href={path} target="_blank" rel="noreferrer">
            <ExternalLinkIcon />
          </a>
        </Button>
      </div>
    </Field>
  );
}
