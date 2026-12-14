"use client";

import { DragDropProvider, useDroppable, type DragOverEvent } from "@dnd-kit/react";
import { useSortable } from "@dnd-kit/react/sortable";
import { cn } from "cn";
import { GripVerticalIcon, LayersIcon, PlusIcon, Trash2Icon, XIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useContext, useRef, useState, type Dispatch, type SetStateAction } from "react";

import { StatusDot } from "@/components/monitors/status-dot";
import { Button } from "@/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { FieldError } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import type { MonitorSummary } from "@/lib/monitors";
import { MAX_DISPLAY_NAME_LENGTH, MAX_GROUP_NAME_LENGTH, MAX_GROUPS } from "@/lib/status-pages";

import { AddMonitorsDialog } from "./add-monitors-dialog";
import { LayoutMessagesContext, useLayoutTranslations } from "./layout-messages";
import {
  addGroup,
  addMonitors,
  findMonitor,
  monitorIds,
  moveGroup,
  moveMonitor,
  removeGroup,
  removeMonitor,
  setShowURL,
  updateGroup,
  updateMonitor,
  type Layout,
  type LayoutGroup,
  type LayoutMonitor,
} from "./layout-state";

// What each draggable and droppable is, so a drag knows what moved where.
type DragData = { kind: "group"; key: string } | { kind: "monitor"; id: number } | { kind: "drop"; key: string };

type Props = {
  layout: Layout;
  setLayout: Dispatch<SetStateAction<Layout>>;
  // Every monitor, for the picker and the status dots.
  monitors: MonitorSummary[];
  // The backend's problems by place, such as "groups.1.name".
  errors: Record<string, string>;
};

// The groups of a page and their monitors. Groups and monitors are dragged
// by their handles (or picked up with Space and moved with the arrow keys);
// a monitor can be dragged into another group, an empty one too. The
// layout changes as it is dragged, and a cancelled drag puts it back.
export function LayoutEditor({ layout, setLayout, monitors, errors }: Props) {
  const t = useLayoutTranslations();
  const before = useRef<Layout | null>(null);
  const [adding, setAdding] = useState<string | null>(null);
  const [dialogOpen, setDialogOpen] = useState(false);
  const byId = new Map(monitors.map((m) => [m.id, m]));
  const onPage = monitorIds(layout);
  const available = monitors.filter((m) => !onPage.has(m.id));
  const addingGroup = layout.find((g) => g.key === adding);

  function dragOver(event: DragOverEvent) {
    const { source, target } = event.operation;
    if (!source || !target || source.id === target.id) return;
    // The layout follows the drag here, so the sortables don't also reorder
    // the elements themselves.
    event.preventDefault();
    const from = source.data as DragData;
    const to = target.data as DragData;
    if (from.kind === "group" && to.kind === "group") {
      setLayout((l) => moveGroup(l, from.key, to.key));
    } else if (from.kind === "monitor" && to.kind === "monitor") {
      setLayout((l) => {
        const at = findMonitor(l, to.id);
        return at ? moveMonitor(l, from.id, l[at.group].key, at.index) : l;
      });
    } else if (from.kind === "monitor" && to.kind === "drop") {
      // Over a group's list but no monitor in it: to the end of that group.
      setLayout((l) => {
        const at = findMonitor(l, from.id);
        return at && l[at.group].key !== to.key ? moveMonitor(l, from.id, to.key) : l;
      });
    }
  }

  const dialog = (
    <AddMonitorsDialog
      open={dialogOpen}
      onOpenChange={setDialogOpen}
      groupName={addingGroup?.name.trim() ?? ""}
      available={available}
      noMonitors={monitors.length === 0}
      onAdd={(picked) => {
        if (adding) setLayout((l) => addMonitors(l, adding, picked));
        setDialogOpen(false);
      }}
    />
  );

  if (layout.length === 0) {
    return (
      <>
        <Empty className="border border-dashed border-input bg-card/50 py-12">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <LayersIcon />
            </EmptyMedia>
            <EmptyTitle>{t("empty")}</EmptyTitle>
            <EmptyDescription>{t("emptyDescription")}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button type="button" onClick={() => setLayout((l) => addGroup(l))}>
              <PlusIcon />
              {t("addGroup")}
            </Button>
          </EmptyContent>
        </Empty>
        {errors.groups && <FieldError>{errors.groups}</FieldError>}
        {dialog}
      </>
    );
  }

  return (
    <div className="flex flex-col gap-4">
      {errors.groups && <FieldError>{errors.groups}</FieldError>}
      <DragDropProvider
        onDragStart={() => {
          before.current = layout;
        }}
        onDragOver={dragOver}
        onDragEnd={(event) => {
          if (event.canceled && before.current) setLayout(before.current);
          before.current = null;
        }}
      >
        <ol className="flex flex-col gap-4">
          {layout.map((group, index) => (
            <GroupCard
              key={group.key}
              group={group}
              index={index}
              byId={byId}
              errors={errors}
              onRename={(name) => setLayout((l) => updateGroup(l, group.key, { name }))}
              onRemove={() => setLayout((l) => removeGroup(l, group.key))}
              onAdd={() => {
                setAdding(group.key);
                setDialogOpen(true);
              }}
              onDisplayName={(id, name) => setLayout((l) => updateMonitor(l, id, name))}
              onShowURL={(id, show) => setLayout((l) => setShowURL(l, id, show))}
              onRemoveMonitor={(id) => setLayout((l) => removeMonitor(l, id))}
            />
          ))}
        </ol>
      </DragDropProvider>
      <Button
        type="button"
        variant="outline"
        className="self-start"
        disabled={layout.length >= MAX_GROUPS}
        onClick={() => setLayout((l) => addGroup(l))}
      >
        <PlusIcon />
        {t("addGroup")}
      </Button>
      {dialog}
    </div>
  );
}

function GroupCard({
  group,
  index,
  byId,
  errors,
  onRename,
  onRemove,
  onAdd,
  onDisplayName,
  onShowURL,
  onRemoveMonitor,
}: {
  group: LayoutGroup;
  index: number;
  byId: Map<number, MonitorSummary>;
  errors: Record<string, string>;
  onRename: (name: string) => void;
  onRemove: () => void;
  onAdd: () => void;
  onDisplayName: (monitorId: number, name: string) => void;
  onShowURL: (monitorId: number, show: boolean) => void;
  onRemoveMonitor: (monitorId: number) => void;
}) {
  const t = useLayoutTranslations();
  const label = group.name.trim() || t("untitledGroup", { number: index + 1 });
  const { ref, handleRef, isDragging } = useSortable({
    id: group.key,
    index,
    type: "group",
    accept: "group",
    data: { kind: "group", key: group.key } satisfies DragData,
  });
  const { ref: dropRef, isDropTarget } = useDroppable({
    id: `drop-${group.key}`,
    accept: "monitor",
    // Below the monitors in it, so a monitor goes between monitors where it can.
    collisionPriority: 1,
    data: { kind: "drop", key: group.key } satisfies DragData,
  });
  const nameError = errors[`groups.${index}.name`];

  return (
    <li ref={ref} className={cn("border bg-card shadow-node", isDragging && "opacity-60")} aria-label={label}>
      <div className="flex items-center gap-2 border-b p-2">
        <Button
          ref={handleRef}
          type="button"
          variant="ghost"
          size="icon-sm"
          className="cursor-grab"
          aria-label={t("moveGroup", { name: label })}
        >
          <GripVerticalIcon />
        </Button>
        <Input
          value={group.name}
          onChange={(e) => onRename(e.target.value)}
          placeholder={t("groupNamePlaceholder")}
          aria-label={t("groupName", { number: index + 1 })}
          aria-invalid={nameError ? true : undefined}
          maxLength={MAX_GROUP_NAME_LENGTH}
          className="h-8"
        />
        <Button type="button" variant="ghost" size="icon-sm" onClick={onRemove} aria-label={t("removeGroup", { name: label })}>
          <Trash2Icon />
        </Button>
      </div>
      {nameError && <FieldError className="px-3 pt-2">{nameError}</FieldError>}
      <ul ref={dropRef} className={cn("flex min-h-14 flex-col gap-1.5 p-2", isDropTarget && "bg-accent/40")}>
        {group.monitors.map((monitor, j) => (
          <MonitorItem
            key={monitor.monitor_id}
            monitor={monitor}
            index={j}
            group={group.key}
            summary={byId.get(monitor.monitor_id)}
            error={errors[`groups.${index}.monitors.${j}.monitor_id`] ?? errors[`groups.${index}.monitors.${j}.display_name`]}
            onDisplayName={(name) => onDisplayName(monitor.monitor_id, name)}
            onShowURL={(show) => onShowURL(monitor.monitor_id, show)}
            onRemove={() => onRemoveMonitor(monitor.monitor_id)}
          />
        ))}
        {group.monitors.length === 0 && (
          <li className="flex min-h-10 items-center justify-center border border-dashed text-xs text-muted-foreground">
            {t("emptyGroup")}
          </li>
        )}
      </ul>
      <div className="border-t p-2">
        <Button type="button" variant="ghost" size="sm" onClick={onAdd}>
          <PlusIcon />
          {t("addMonitors")}
        </Button>
      </div>
    </li>
  );
}

function MonitorItem({
  monitor,
  index,
  group,
  summary,
  error,
  onDisplayName,
  onShowURL,
  onRemove,
}: {
  monitor: LayoutMonitor;
  index: number;
  group: string;
  summary: MonitorSummary | undefined;
  error: string | undefined;
  onDisplayName: (name: string) => void;
  onShowURL: (show: boolean) => void;
  onRemove: () => void;
}) {
  const t = useLayoutTranslations();
  const ts = useTranslations("Monitors");
  const name = summary?.name ?? monitor.monitor_name;
  // Only a status page shows URLs, and only a monitor with one has the switch.
  const url = useContext(LayoutMessagesContext) === "StatusPageLayout" ? summary?.url : null;
  const { ref, handleRef, isDragging } = useSortable({
    id: `monitor-${monitor.monitor_id}`,
    index,
    group,
    type: "monitor",
    accept: "monitor",
    data: { kind: "monitor", id: monitor.monitor_id } satisfies DragData,
  });

  return (
    <li ref={ref} className={cn("flex flex-col gap-1 border bg-background p-1.5", isDragging && "opacity-60")} aria-label={name}>
      <div className="flex items-center gap-2">
        <Button
          ref={handleRef}
          type="button"
          variant="ghost"
          size="icon-sm"
          className="cursor-grab"
          aria-label={t("moveMonitor", { name })}
        >
          <GripVerticalIcon />
        </Button>
        {summary && <StatusDot status={summary.status} label={ts(`status.${summary.status}`)} />}
        <span className="w-32 shrink-0 truncate text-sm sm:w-40" title={name}>
          {name}
        </span>
        <Input
          value={monitor.display_name}
          onChange={(e) => onDisplayName(e.target.value)}
          placeholder={t("displayNamePlaceholder")}
          aria-label={t("displayName", { name })}
          aria-invalid={error ? true : undefined}
          maxLength={MAX_DISPLAY_NAME_LENGTH}
          className="h-8 min-w-0 flex-1"
        />
        <Button type="button" variant="ghost" size="icon-sm" onClick={onRemove} aria-label={t("removeMonitor", { name })}>
          <XIcon />
        </Button>
      </div>
      {url && (
        <label className="flex min-w-0 items-center gap-2 px-1 text-xs text-muted-foreground">
          <Switch size="sm" checked={monitor.show_url} onCheckedChange={onShowURL} aria-label={t("showUrlFor", { name })} />
          <span className="shrink-0">{t("showUrl")}</span>
          <span className="truncate font-mono" title={url}>
            {url}
          </span>
        </label>
      )}
      {error && <FieldError className="px-1">{error}</FieldError>}
    </li>
  );
}
