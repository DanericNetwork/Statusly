"use client";

import { MoreHorizontalIcon, PencilIcon, PlusIcon, Trash2Icon, TvIcon } from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";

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
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { deleteDisplay, listDisplays, type Display } from "@/lib/displays";

import { useTemplateName } from "./choice-field";
import { NewDisplayDialog } from "./new-display-dialog";

type State = { kind: "loading" } | { kind: "failed" } | { kind: "ready"; displays: Display[] };

// Every display with its address, template and how a screen gets in.
export function Displays() {
  const t = useTranslations("Displays");
  const templateName = useTemplateName();
  const router = useRouter();
  const [state, setState] = useState<State>({ kind: "loading" });
  const [creating, setCreating] = useState(false);
  const [removing, setRemoving] = useState<Display | null>(null);
  const [confirmOpen, setConfirmOpen] = useState(false);

  const load = useCallback(() => {
    listDisplays().then(
      (displays) => setState({ kind: "ready", displays }),
      () => setState({ kind: "failed" }),
    );
  }, []);

  useEffect(load, [load]);

  async function remove() {
    if (!removing) return;
    try {
      await deleteDisplay(removing.id);
      setState((s) => (s.kind === "ready" ? { kind: "ready", displays: s.displays.filter((d) => d.id !== removing.id) } : s));
      toast.success(t("deletedToast", { name: removing.name }));
    } catch {
      toast.error(t("failed"));
    }
  }

  if (state.kind === "loading") {
    return (
      <div className="flex flex-col gap-4" aria-busy>
        <Skeleton className="h-8 w-40" />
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
    <NewDisplayDialog open={creating} onOpenChange={setCreating} onCreated={(display) => router.push(`/admin/displays/${display.id}`)} />
  );

  if (state.displays.length === 0) {
    return (
      <>
        <Empty className="border border-dashed border-input bg-card/50 py-16">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <TvIcon />
            </EmptyMedia>
            <EmptyTitle>{t("empty")}</EmptyTitle>
            <EmptyDescription>{t("emptyDescription")}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button onClick={() => setCreating(true)}>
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
      <Button className="self-start" onClick={() => setCreating(true)}>
        <PlusIcon />
        {t("add")}
      </Button>

      <div className="border bg-card shadow-node">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("display")}</TableHead>
              <TableHead className="hidden md:table-cell">{t("template")}</TableHead>
              <TableHead className="w-36">{t("access")}</TableHead>
              <TableHead className="w-12">
                <span className="sr-only">{t("actions")}</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {state.displays.map((display) => (
              <TableRow key={display.id}>
                <TableCell>
                  <div className="flex min-w-0 flex-col">
                    <Link href={`/admin/displays/${display.id}`} className="truncate font-medium hover:underline">
                      {display.name}
                    </Link>
                    <span className="truncate font-mono text-xs text-muted-foreground">{display.slug}</span>
                  </div>
                </TableCell>
                <TableCell className="hidden md:table-cell">{templateName(display.template)}</TableCell>
                <TableCell>
                  {display.access === "public" ? <Badge>{t("accessPublic")}</Badge> : <Badge variant="outline">{t("accessToken")}</Badge>}
                </TableCell>
                <TableCell className="text-right">
                  <DropdownMenu modal={false}>
                    <DropdownMenuTrigger asChild>
                      <Button variant="ghost" size="icon-sm" aria-label={t("actionsFor", { name: display.name })}>
                        <MoreHorizontalIcon />
                      </Button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end" className="min-w-44">
                      <DropdownMenuItem asChild>
                        <Link href={`/admin/displays/${display.id}`}>
                          <PencilIcon />
                          {t("edit")}
                        </Link>
                      </DropdownMenuItem>
                      <DropdownMenuSeparator />
                      <DropdownMenuItem
                        variant="destructive"
                        onSelect={() => {
                          setRemoving(display);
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
            ))}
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
