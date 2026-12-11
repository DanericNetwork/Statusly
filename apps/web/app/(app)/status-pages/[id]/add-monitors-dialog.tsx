"use client";

import { SearchIcon } from "lucide-react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { useId, useState } from "react";

import { StatusDot } from "@/components/monitors/status-dot";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import type { MonitorSummary } from "@/lib/monitors";

// Picks monitors to add to a group: every monitor not on the page yet,
// with a search by name.
export function AddMonitorsDialog({
  open,
  onOpenChange,
  groupName,
  available,
  noMonitors,
  onAdd,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  groupName: string;
  // The monitors that aren't on the page yet.
  available: MonitorSummary[];
  // Whether there are no monitors at all, rather than all on the page.
  noMonitors: boolean;
  onAdd: (monitors: MonitorSummary[]) => void;
}) {
  const t = useTranslations("StatusPageLayout");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{groupName ? t("addToGroupTitle", { name: groupName }) : t("addTitle")}</DialogTitle>
          <DialogDescription>{t("addDescription")}</DialogDescription>
        </DialogHeader>
        <Picker available={available} noMonitors={noMonitors} onAdd={onAdd} />
      </DialogContent>
    </Dialog>
  );
}

function Picker({ available, noMonitors, onAdd }: { available: MonitorSummary[]; noMonitors: boolean; onAdd: (monitors: MonitorSummary[]) => void }) {
  const t = useTranslations("StatusPageLayout");
  const id = useId();
  const [query, setQuery] = useState("");
  const [picked, setPicked] = useState<Set<number>>(new Set());
  const q = query.trim().toLowerCase();
  const shown = available.filter((m) => m.name.toLowerCase().includes(q));

  function toggle(monitorId: number, on: boolean) {
    setPicked((s) => {
      const next = new Set(s);
      if (on) next.add(monitorId);
      else next.delete(monitorId);
      return next;
    });
  }

  if (available.length === 0) {
    return (
      <>
        <p className="text-sm text-muted-foreground">
          {noMonitors
            ? t.rich("noMonitors", { link: (chunks) => <Link href="/monitors" className="underline">{chunks}</Link> })
            : t("allOnPage")}
        </p>
        <DialogFooter>
          <DialogClose asChild>
            <Button variant="outline">{t("close")}</Button>
          </DialogClose>
        </DialogFooter>
      </>
    );
  }

  return (
    <>
      <div className="relative">
        <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
        <Input
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder={t("search")}
          aria-label={t("search")}
          className="pl-8"
        />
      </div>
      <ul className="-mx-1 flex max-h-72 flex-col overflow-y-auto">
        {shown.map((m) => (
          <li key={m.id}>
            <label htmlFor={`${id}-${m.id}`} className="flex cursor-pointer items-center gap-3 px-1 py-2 hover:bg-accent/50">
              <Checkbox id={`${id}-${m.id}`} checked={picked.has(m.id)} onCheckedChange={(on) => toggle(m.id, on === true)} />
              <StatusDot status={m.status} />
              <span className="truncate text-sm">{m.name}</span>
            </label>
          </li>
        ))}
        {shown.length === 0 && <li className="px-1 py-2 text-sm text-muted-foreground">{t("noMatch")}</li>}
      </ul>
      <DialogFooter>
        <DialogClose asChild>
          <Button variant="outline">{t("cancel")}</Button>
        </DialogClose>
        <Button disabled={picked.size === 0} onClick={() => onAdd(available.filter((m) => picked.has(m.id)))}>
          {t("addCount", { count: picked.size })}
        </Button>
      </DialogFooter>
    </>
  );
}
