"use client";

import { LayersIcon, MoreHorizontalIcon, PencilIcon, PlusIcon, Trash2Icon } from "lucide-react";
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
import { deleteRotation, listRotations, type Rotation } from "@/lib/rotations";

import { NewRotationDialog } from "./new-rotation-dialog";

type State = { kind: "loading" } | { kind: "failed" } | { kind: "ready"; rotations: Rotation[] };

// Every rotation: one screen that shows several displays in turn.
export function Rotations() {
  const t = useTranslations("Rotations");
  const router = useRouter();
  const [state, setState] = useState<State>({ kind: "loading" });
  const [creating, setCreating] = useState(false);
  const [removing, setRemoving] = useState<Rotation | null>(null);
  const [confirmOpen, setConfirmOpen] = useState(false);

  const load = useCallback(() => {
    listRotations().then(
      (rotations) => setState({ kind: "ready", rotations }),
      () => setState({ kind: "failed" }),
    );
  }, []);

  useEffect(load, [load]);

  async function remove() {
    if (!removing) return;
    try {
      await deleteRotation(removing.id);
      setState((s) => (s.kind === "ready" ? { kind: "ready", rotations: s.rotations.filter((r) => r.id !== removing.id) } : s));
      toast.success(t("deletedToast", { name: removing.name }));
    } catch {
      toast.error(t("failed"));
    }
  }

  const dialog = (
    <NewRotationDialog
      open={creating}
      onOpenChange={setCreating}
      onCreated={(rotation) => router.push(`/admin/displays/rotations/${rotation.id}`)}
    />
  );

  let body;
  if (state.kind === "loading") {
    body = <Skeleton className="h-32 w-full" aria-busy />;
  } else if (state.kind === "failed") {
    body = (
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
  } else if (state.rotations.length === 0) {
    body = (
      <Empty className="border border-dashed border-input bg-card/50 py-12">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <LayersIcon />
          </EmptyMedia>
          <EmptyTitle>{t("empty")}</EmptyTitle>
          <EmptyDescription>{t("emptyDescription")}</EmptyDescription>
        </EmptyHeader>
        <EmptyContent>
          <Button variant="outline" onClick={() => setCreating(true)}>
            <PlusIcon />
            {t("add")}
          </Button>
        </EmptyContent>
      </Empty>
    );
  } else {
    body = (
      <>
        <Button variant="outline" className="self-start" onClick={() => setCreating(true)}>
          <PlusIcon />
          {t("add")}
        </Button>
        <div className="border bg-card shadow-node">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("rotation")}</TableHead>
                <TableHead className="hidden md:table-cell">{t("displays")}</TableHead>
                <TableHead className="w-36">{t("access")}</TableHead>
                <TableHead className="w-12">
                  <span className="sr-only">{t("actions")}</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {state.rotations.map((rotation) => (
                <TableRow key={rotation.id}>
                  <TableCell>
                    <div className="flex min-w-0 flex-col">
                      <Link href={`/admin/displays/rotations/${rotation.id}`} className="truncate font-medium hover:underline">
                        {rotation.name}
                      </Link>
                      <span className="truncate font-mono text-xs text-muted-foreground">{rotation.slug}</span>
                    </div>
                  </TableCell>
                  <TableCell className="hidden tabular-nums md:table-cell">{t("displayCount", { count: rotation.displays ?? 0 })}</TableCell>
                  <TableCell>
                    {rotation.access === "public" ? <Badge>{t("accessPublic")}</Badge> : <Badge variant="outline">{t("accessToken")}</Badge>}
                  </TableCell>
                  <TableCell className="text-right">
                    <DropdownMenu modal={false}>
                      <DropdownMenuTrigger asChild>
                        <Button variant="ghost" size="icon-sm" aria-label={t("actionsFor", { name: rotation.name })}>
                          <MoreHorizontalIcon />
                        </Button>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end" className="min-w-44">
                        <DropdownMenuItem asChild>
                          <Link href={`/admin/displays/rotations/${rotation.id}`}>
                            <PencilIcon />
                            {t("edit")}
                          </Link>
                        </DropdownMenuItem>
                        <DropdownMenuSeparator />
                        <DropdownMenuItem
                          variant="destructive"
                          onSelect={() => {
                            setRemoving(rotation);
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
      </>
    );
  }

  return (
    <section className="flex flex-col gap-4" aria-labelledby="rotations-heading">
      <div className="flex flex-col gap-1">
        <h2 id="rotations-heading" className="font-heading text-lg font-medium tracking-tight">
          {t("title")}
        </h2>
        <p className="text-sm text-muted-foreground">{t("description")}</p>
      </div>
      {body}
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
    </section>
  );
}
