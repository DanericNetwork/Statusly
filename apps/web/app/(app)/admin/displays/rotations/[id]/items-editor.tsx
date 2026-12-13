"use client";

import { ArrowDownIcon, ArrowUpIcon, PlusIcon, TvIcon, XIcon } from "lucide-react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { useId, useState } from "react";

import { Button } from "@/components/ui/button";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import type { Display, DisplayAccess } from "@/lib/displays";
import {
  DEFAULT_ROTATION_SECONDS,
  MAX_ROTATION_DISPLAYS,
  MAX_ROTATION_SECONDS,
  MIN_ROTATION_SECONDS,
  type RotationItem,
} from "@/lib/rotations";

import { useTemplateName } from "../../choice-field";

// What is wrong with the items before saving, by place, as the backend
// names it: seconds out of range, a display that is gone, or a private
// display in a public rotation. The values are message keys under
// RotationEditor.
export function itemProblems(items: RotationItem[], displays: ReadonlyMap<number, Display>, access: DisplayAccess): Record<string, string> {
  const out: Record<string, string> = {};
  items.forEach((it, i) => {
    const display = displays.get(it.display_id);
    if (!display) out[`items.${i}.display_id`] = "missingDisplay";
    else if (access === "public" && display.access !== "public") out[`items.${i}.display_id`] = "needsPublic";
    if (!Number.isInteger(it.seconds) || it.seconds < MIN_ROTATION_SECONDS || it.seconds > MAX_ROTATION_SECONDS) {
      out[`items.${i}.seconds`] = "secondsRange";
    }
  });
  return out;
}

const KEYS = new Set(["missingDisplay", "needsPublic", "secondsRange"]);

// The displays of a rotation, in order, each with how long it shows:
// moved with the arrows, removed with the cross, and added from the
// displays not in it yet. errors are problems by place, such as
// "items.2.seconds": message keys from itemProblems or the backend's text.
export function ItemsEditor({
  items,
  setItems,
  displays,
  errors,
}: {
  items: RotationItem[];
  setItems: (items: RotationItem[]) => void;
  displays: Display[];
  errors: Record<string, string>;
}) {
  const t = useTranslations("RotationEditor");
  const templateName = useTemplateName();
  const id = useId();
  const [picked, setPicked] = useState("");
  const byId = new Map(displays.map((d) => [d.id, d]));
  const inRotation = new Set(items.map((it) => it.display_id));
  const available = displays.filter((d) => !inRotation.has(d.id));
  const text = (message: string | undefined) =>
    message === undefined
      ? undefined
      : KEYS.has(message)
        ? t(message as "secondsRange", { min: MIN_ROTATION_SECONDS, max: MAX_ROTATION_SECONDS })
        : message;

  function move(from: number, to: number) {
    const next = [...items];
    const [item] = next.splice(from, 1);
    next.splice(to, 0, item);
    setItems(next);
  }

  function update(i: number, seconds: number) {
    setItems(items.map((it, j) => (j === i ? { ...it, seconds } : it)));
  }

  function add() {
    const display = available.find((d) => String(d.id) === picked);
    if (!display) return;
    setItems([...items, { display_id: display.id, seconds: DEFAULT_ROTATION_SECONDS }]);
    setPicked("");
  }

  return (
    <div className="flex flex-col gap-4">
      {errors.items && <FieldError>{text(errors.items)}</FieldError>}
      {items.length === 0 ? (
        <Empty className="border border-dashed border-input bg-card/50 py-8">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <TvIcon />
            </EmptyMedia>
            <EmptyTitle>{t("noDisplays")}</EmptyTitle>
            {displays.length === 0 && (
              <EmptyDescription>{t.rich("noDisplaysYet", { link: (chunks) => <Link href="/admin/displays">{chunks}</Link> })}</EmptyDescription>
            )}
          </EmptyHeader>
        </Empty>
      ) : (
        <ol className="flex flex-col border bg-card shadow-node">
          {items.map((item, i) => {
            const display = byId.get(item.display_id);
            const name = display?.name ?? t("unknownDisplay");
            const displayError = text(errors[`items.${i}.display_id`]);
            const secondsError = text(errors[`items.${i}.seconds`]);
            const secondsId = `${id}-seconds-${i}`;
            return (
              <li key={item.display_id} className="flex flex-col gap-1 border-b px-3 py-2 last:border-b-0">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="w-6 shrink-0 text-sm text-muted-foreground tabular-nums">{i + 1}.</span>
                  <div className="flex min-w-0 flex-1 flex-col">
                    <span className="truncate text-sm font-medium">{name}</span>
                    {display && <span className="truncate text-xs text-muted-foreground">{templateName(display.template)}</span>}
                  </div>
                  <div className="flex items-center gap-1.5">
                    <label htmlFor={secondsId} className="sr-only">
                      {t("secondsFor", { name })}
                    </label>
                    <Input
                      id={secondsId}
                      type="number"
                      inputMode="numeric"
                      min={MIN_ROTATION_SECONDS}
                      max={MAX_ROTATION_SECONDS}
                      step={1}
                      className="w-20 text-right tabular-nums"
                      value={Number.isNaN(item.seconds) ? "" : item.seconds}
                      aria-invalid={secondsError !== undefined || undefined}
                      onChange={(e) => update(i, e.target.value === "" ? Number.NaN : Number(e.target.value))}
                    />
                    <span className="text-sm text-muted-foreground">{t("secondsUnit")}</span>
                  </div>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    disabled={i === 0}
                    onClick={() => move(i, i - 1)}
                    aria-label={t("moveUp", { name })}
                  >
                    <ArrowUpIcon />
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    disabled={i === items.length - 1}
                    onClick={() => move(i, i + 1)}
                    aria-label={t("moveDown", { name })}
                  >
                    <ArrowDownIcon />
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    onClick={() => setItems(items.filter((_, j) => j !== i))}
                    aria-label={t("remove", { name })}
                  >
                    <XIcon />
                  </Button>
                </div>
                {displayError && <FieldError>{displayError}</FieldError>}
                {secondsError && <FieldError>{secondsError}</FieldError>}
              </li>
            );
          })}
        </ol>
      )}

      {displays.length > 0 &&
        (available.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t("allDisplaysAdded")}</p>
        ) : (
          <Field orientation="horizontal" className="items-end">
            <div className="flex min-w-0 flex-1 flex-col gap-2">
              <FieldLabel htmlFor={id}>{t("pickDisplay")}</FieldLabel>
              <Select value={picked} onValueChange={setPicked}>
                <SelectTrigger id={id} className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {available.map((d) => (
                    <SelectItem key={d.id} value={String(d.id)}>
                      {d.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <Button type="button" variant="outline" disabled={picked === "" || items.length >= MAX_ROTATION_DISPLAYS} onClick={add}>
              <PlusIcon />
              {t("addDisplay")}
            </Button>
          </Field>
        ))}
    </div>
  );
}
