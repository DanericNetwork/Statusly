"use client";

import { ExternalLinkIcon, LockIcon, MoreHorizontalIcon, PanelsTopLeftIcon, PencilIcon, PlusIcon, Trash2Icon } from "lucide-react";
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
import { deleteStatusPage, listStatusPages, publicPath, type StatusPage } from "@/lib/status-pages";

import { NewPageDialog } from "./new-page-dialog";

type State = { kind: "loading" } | { kind: "failed" } | { kind: "ready"; pages: StatusPage[] };

// Every status page with its address and whether it is public. A draft
// isn't public, so it has no link to its public page.
export function StatusPages() {
  const t = useTranslations("StatusPages");
  const router = useRouter();
  const [state, setState] = useState<State>({ kind: "loading" });
  const [creating, setCreating] = useState(false);
  const [removing, setRemoving] = useState<StatusPage | null>(null);
  const [confirmOpen, setConfirmOpen] = useState(false);

  const load = useCallback(() => {
    listStatusPages().then(
      (pages) => setState({ kind: "ready", pages }),
      () => setState({ kind: "failed" }),
    );
  }, []);

  useEffect(load, [load]);

  async function remove() {
    if (!removing) return;
    try {
      await deleteStatusPage(removing.id);
      setState((s) => (s.kind === "ready" ? { kind: "ready", pages: s.pages.filter((p) => p.id !== removing.id) } : s));
      toast.success(t("deletedToast", { title: removing.title }));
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
    <NewPageDialog open={creating} onOpenChange={setCreating} onCreated={(page) => router.push(`/status-pages/${page.id}`)} />
  );

  if (state.pages.length === 0) {
    return (
      <>
        <Empty className="border border-dashed border-input bg-card/50 py-16">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <PanelsTopLeftIcon />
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
              <TableHead>{t("page")}</TableHead>
              <TableHead className="w-48">{t("state")}</TableHead>
              <TableHead className="hidden md:table-cell">{t("publicPage")}</TableHead>
              <TableHead className="w-12">
                <span className="sr-only">{t("actions")}</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {state.pages.map((page) => (
              <TableRow key={page.id}>
                <TableCell>
                  <div className="flex min-w-0 flex-col">
                    <Link href={`/status-pages/${page.id}`} className="truncate font-medium hover:underline">
                      {page.title}
                    </Link>
                    <span className="truncate font-mono text-xs text-muted-foreground">{page.slug}</span>
                  </div>
                </TableCell>
                <TableCell>
                  <div className="flex flex-wrap items-center gap-1.5">
                    {page.published ? <Badge>{t("published")}</Badge> : <Badge variant="outline">{t("draft")}</Badge>}
                    {page.password_protected && (
                      <Badge variant="secondary">
                        <LockIcon aria-hidden />
                        {t("passwordProtected")}
                      </Badge>
                    )}
                  </div>
                </TableCell>
                <TableCell className="hidden md:table-cell">
                  {page.published ? (
                    <a
                      href={publicPath(page.slug)}
                      target="_blank"
                      rel="noreferrer"
                      className="inline-flex items-center gap-1.5 font-mono text-xs hover:underline"
                    >
                      {publicPath(page.slug)}
                      <ExternalLinkIcon className="size-3" aria-hidden />
                    </a>
                  ) : (
                    <span className="text-xs text-muted-foreground">{t("notPublic")}</span>
                  )}
                </TableCell>
                <TableCell className="text-right">
                  <DropdownMenu modal={false}>
                    <DropdownMenuTrigger asChild>
                      <Button variant="ghost" size="icon-sm" aria-label={t("actionsFor", { title: page.title })}>
                        <MoreHorizontalIcon />
                      </Button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end" className="min-w-44">
                      <DropdownMenuItem asChild>
                        <Link href={`/status-pages/${page.id}`}>
                          <PencilIcon />
                          {t("edit")}
                        </Link>
                      </DropdownMenuItem>
                      {page.published && (
                        <DropdownMenuItem asChild>
                          <a href={publicPath(page.slug)} target="_blank" rel="noreferrer">
                            <ExternalLinkIcon />
                            {t("open")}
                          </a>
                        </DropdownMenuItem>
                      )}
                      <DropdownMenuSeparator />
                      <DropdownMenuItem
                        variant="destructive"
                        onSelect={() => {
                          setRemoving(page);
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
                <AlertDialogTitle>{t("deleteTitle", { title: removing.title })}</AlertDialogTitle>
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
