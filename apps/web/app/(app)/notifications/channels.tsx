"use client";

import { BellIcon, MoreHorizontalIcon, PencilIcon, PlusIcon, SendIcon, Trash2Icon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";

import { ChannelDialog } from "@/components/notifications/channel-dialog";
import { channelType, useChannelTypeText } from "@/components/notifications/types";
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
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { deleteChannel, listChannels, testChannel, updateChannel, type Channel } from "@/lib/notifications";

type State = { kind: "loading" } | { kind: "failed" } | { kind: "ready"; channels: Channel[] };

function byName(a: Channel, b: Channel) {
  return a.name.localeCompare(b.name, undefined, { sensitivity: "base" }) || a.id - b.id;
}

// The notification channels: where alerts go, each with its type, whether
// new monitors get it and whether it is on. Channels are shared by every
// signed-in user, like monitors.
export function Channels() {
  const t = useTranslations("Channels");
  const typeText = useChannelTypeText();
  const typeMessages = useTranslations("ChannelTypes");
  const [state, setState] = useState<State>({ kind: "loading" });
  // The dialog's channel, or null to add one. It stays while the dialog
  // animates out.
  const [editing, setEditing] = useState<Channel | null>(null);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [removing, setRemoving] = useState<Channel | null>(null);
  const [confirmOpen, setConfirmOpen] = useState(false);

  const load = useCallback(() => {
    listChannels().then(
      (channels) => setState({ kind: "ready", channels }),
      () => setState({ kind: "failed" }),
    );
  }, []);

  useEffect(load, [load]);

  // Puts a changed or new channel in the list, kept in name order.
  function put(channel: Channel) {
    setState((s) => {
      if (s.kind !== "ready") return s;
      const rest = s.channels.filter((c) => c.id !== channel.id);
      return { kind: "ready", channels: [...rest, channel].sort(byName) };
    });
  }

  function edit(channel: Channel | null) {
    setEditing(channel);
    setDialogOpen(true);
  }

  async function setEnabled(channel: Channel, enabled: boolean) {
    try {
      put(await updateChannel(channel.id, { enabled }));
      toast.success(t(enabled ? "enabledToast" : "disabledToast", { name: channel.name }));
    } catch {
      toast.error(t("failed"));
    }
  }

  async function test(channel: Channel) {
    try {
      const result = await testChannel(channel.id);
      if (result.ok) toast.success(t("testSent", { name: channel.name }));
      else toast.error(t("testError", { name: channel.name }), { description: result.error });
    } catch {
      toast.error(t("failed"));
    }
  }

  async function remove() {
    if (!removing) return;
    try {
      await deleteChannel(removing.id);
      setState((s) => (s.kind === "ready" ? { kind: "ready", channels: s.channels.filter((c) => c.id !== removing.id) } : s));
      toast.success(t("deletedToast", { name: removing.name }));
    } catch {
      toast.error(t("failed"));
    }
  }

  if (state.kind === "loading") {
    return (
      <div className="flex flex-col gap-4" aria-busy>
        <Skeleton className="h-8 w-32" />
        <Skeleton className="h-48 w-full" />
      </div>
    );
  }

  if (state.kind === "failed") {
    return (
      <div className="flex flex-col items-start gap-4">
        <p className="text-muted-foreground">{t("loadFailed")}</p>
        <Button
          variant="outline"
          onClick={() => {
            setState({ kind: "loading" });
            load();
          }}
        >
          {t("retry")}
        </Button>
      </div>
    );
  }

  const dialog = (
    <ChannelDialog
      open={dialogOpen}
      onOpenChange={setDialogOpen}
      channel={editing}
      onSaved={(saved) => {
        put(saved);
        setDialogOpen(false);
      }}
    />
  );

  if (state.channels.length === 0) {
    return (
      <>
        <Empty className="border border-dashed border-input bg-card/50 py-16">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <BellIcon />
            </EmptyMedia>
            <EmptyTitle>{t("empty")}</EmptyTitle>
            <EmptyDescription>{t("emptyDescription")}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button onClick={() => edit(null)}>
              <PlusIcon />
              {t("add")}
            </Button>
          </EmptyContent>
        </Empty>
        {dialog}
      </>
    );
  }

  return (
    <div className="flex flex-col gap-4">
      <Button className="self-start" onClick={() => edit(null)}>
        <PlusIcon />
        {t("add")}
      </Button>

      <div className="border bg-card shadow-node">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("name")}</TableHead>
              <TableHead className="hidden sm:table-cell">{t("type")}</TableHead>
              <TableHead className="w-24">{t("enabled")}</TableHead>
              <TableHead className="w-12">
                <span className="sr-only">{t("actions")}</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {state.channels.map((channel) => {
              const def = channelType(channel.type);
              const Icon = def?.icon ?? BellIcon;
              const target = def?.target(channel.config, typeMessages) ?? "";
              return (
                <TableRow key={channel.id} className={channel.enabled ? undefined : "text-muted-foreground"}>
                  <TableCell>
                    <div className="flex items-center gap-3">
                      <Icon className="size-4 shrink-0 text-muted-foreground" aria-label={typeText.name(channel.type)} />
                      <div className="flex min-w-0 flex-col">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="truncate font-medium">{channel.name}</span>
                          {channel.is_default && <Badge variant="secondary">{t("default")}</Badge>}
                        </div>
                        {target && <span className="truncate font-mono text-xs text-muted-foreground">{target}</span>}
                      </div>
                    </div>
                  </TableCell>
                  <TableCell className="hidden sm:table-cell">{typeText.name(channel.type)}</TableCell>
                  <TableCell>
                    <Switch
                      checked={channel.enabled}
                      onCheckedChange={(on) => void setEnabled(channel, on)}
                      aria-label={t("enabledFor", { name: channel.name })}
                    />
                  </TableCell>
                  <TableCell className="text-right">
                    <DropdownMenu modal={false}>
                      <DropdownMenuTrigger asChild>
                        <Button variant="ghost" size="icon-sm" aria-label={t("actionsFor", { name: channel.name })}>
                          <MoreHorizontalIcon />
                        </Button>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end" className="min-w-44">
                        <DropdownMenuItem onSelect={() => edit(channel)} disabled={!def}>
                          <PencilIcon />
                          {t("edit")}
                        </DropdownMenuItem>
                        <DropdownMenuItem onSelect={() => void test(channel)}>
                          <SendIcon />
                          {t("test")}
                        </DropdownMenuItem>
                        <DropdownMenuSeparator />
                        <DropdownMenuItem
                          variant="destructive"
                          onSelect={() => {
                            setRemoving(channel);
                            setConfirmOpen(true);
                          }}
                        >
                          <Trash2Icon />
                          {t("delete")}
                        </DropdownMenuItem>
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      </div>

      {dialog}

      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent>
          {removing && (
            <>
              <AlertDialogHeader>
                <AlertDialogTitle>{t("deleteTitle", { name: removing.name })}</AlertDialogTitle>
                <AlertDialogDescription>{t("deleteDescription")}</AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>{t("cancel")}</AlertDialogCancel>
                <AlertDialogAction variant="destructive" onClick={() => void remove()}>
                  {t("delete")}
                </AlertDialogAction>
              </AlertDialogFooter>
            </>
          )}
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
