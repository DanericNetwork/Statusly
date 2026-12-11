"use client";

import { ImageIcon, Trash2Icon, UploadIcon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";
import { useId, useRef, useState } from "react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { fieldErrors } from "@/lib/api";
import {
  IMAGE_TYPES,
  MAX_IMAGE_SIZE,
  removeStatusPageImage,
  setStatusPageImage,
  type ImageKind,
  type StatusPage,
} from "@/lib/status-pages";

// A page's logo or favicon. A picked file is uploaded at once, apart from
// the form's Save, and the backend reads its type from the file itself.
export function ImageField({
  page,
  kind,
  label,
  description,
  onChange,
}: {
  page: StatusPage;
  kind: ImageKind;
  label: string;
  description: string;
  onChange: (page: StatusPage) => void;
}) {
  const t = useTranslations("StatusPageEditor");
  const format = useFormatter();
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const image = page[kind];

  async function run(action: () => Promise<StatusPage>) {
    setBusy(true);
    setError(null);
    try {
      onChange(await action());
    } catch (err) {
      const message = fieldErrors(err)[kind];
      if (message) setError(message);
      else toast.error(t("imageFailed"));
    } finally {
      setBusy(false);
    }
  }

  function pick(file: File | undefined) {
    if (input.current) input.current.value = "";
    if (!file) return;
    if (file.size > MAX_IMAGE_SIZE) {
      setError(t("imageTooLarge"));
      return;
    }
    void run(() => setStatusPageImage(page.id, kind, file));
  }

  return (
    <Field data-invalid={error ? true : undefined}>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <div className="flex items-center gap-3">
        <div className="flex size-14 shrink-0 items-center justify-center border bg-field">
          {image ? (
            // Served by the backend in any accepted type, SVG included.
            // eslint-disable-next-line @next/next/no-img-element
            <img src={image.url} alt={t("currentImage", { label })} className="max-h-12 max-w-12 object-contain" />
          ) : (
            <ImageIcon className="size-5 text-muted-foreground" aria-hidden />
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <input
            ref={input}
            id={id}
            type="file"
            accept={IMAGE_TYPES}
            className="sr-only"
            aria-describedby={`${id}-description`}
            onChange={(e) => pick(e.target.files?.[0])}
          />
          <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => input.current?.click()}>
            <UploadIcon />
            {image ? t("replaceImage") : t("uploadImage")}
          </Button>
          {image && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={busy}
              onClick={() => void run(() => removeStatusPageImage(page.id, kind))}
            >
              <Trash2Icon />
              {t("removeImage")}
            </Button>
          )}
          {image && (
            <span className="font-mono text-xs text-muted-foreground">
              {format.number(image.size / 1024, { maximumFractionDigits: 1 })} KB
            </span>
          )}
        </div>
      </div>
      <FieldDescription id={`${id}-description`}>{description}</FieldDescription>
      {error && <FieldError>{error}</FieldError>}
    </Field>
  );
}
