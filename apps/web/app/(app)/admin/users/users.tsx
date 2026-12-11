"use client";

import { KeyRoundIcon, MoreHorizontalIcon, PlusIcon, ShieldIcon, UserIcon, UserCheckIcon, UserXIcon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";
import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";

import { useSession } from "@/components/app-shell/session-context";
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
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import {
  listUsers,
  resetPassword,
  updateUser,
  type AdminUser,
  type WithTemporaryPassword,
} from "@/lib/admin-users";
import { errorCode } from "@/lib/api";
import type { Role } from "@/lib/auth";

import { CreateUserDialog } from "./create-user-dialog";
import { TemporaryPasswordDialog } from "./temporary-password-dialog";

type State = { kind: "loading" } | { kind: "failed" } | { kind: "ready"; users: AdminUser[] };

// An action that asks first: both sign the user out everywhere.
type Confirm = { kind: "disable" | "reset"; user: AdminUser };

// The users page: every account with its role and state, and the actions
// an admin may take on it. The admin's own row has no actions: the backend
// refuses to let admins demote, disable or reset themselves.
export function Users() {
  const t = useTranslations("Users");
  const format = useFormatter();
  const { user: me } = useSession();
  const [state, setState] = useState<State>({ kind: "loading" });
  const [creating, setCreating] = useState(false);
  // The last action asked about stays while the dialog animates out.
  const [confirm, setConfirm] = useState<Confirm | null>(null);
  const [confirming, setConfirming] = useState(false);
  const [temporary, setTemporary] = useState<WithTemporaryPassword | null>(null);

  const load = useCallback(() => {
    listUsers().then(
      (users) => setState({ kind: "ready", users }),
      () => setState({ kind: "failed" }),
    );
  }, []);

  useEffect(load, [load]);

  function retry() {
    setState({ kind: "loading" });
    load();
  }

  // Puts a changed or new user in the list.
  function put(user: AdminUser) {
    setState((s) => {
      if (s.kind !== "ready") return s;
      const known = s.users.some((u) => u.id === user.id);
      return { kind: "ready", users: known ? s.users.map((u) => (u.id === user.id ? user : u)) : [...s.users, user] };
    });
  }

  function refused(err: unknown) {
    const code = errorCode(err);
    if (code === "cannot_demote_self") toast.error(t("cannotDemoteSelf"));
    else if (code === "cannot_disable_self") toast.error(t("cannotDisableSelf"));
    else if (code === "cannot_reset_self") toast.error(t("cannotResetSelf"));
    else toast.error(t("failed"));
  }

  async function setRole(user: AdminUser, role: Role) {
    try {
      put(await updateUser(user.id, { role }));
      toast.success(t(role === "admin" ? "nowAdmin" : "nowMember", { email: user.email }));
    } catch (err) {
      refused(err);
    }
  }

  async function setDisabled(user: AdminUser, disabled: boolean) {
    try {
      put(await updateUser(user.id, { disabled }));
      toast.success(t(disabled ? "disabledToast" : "enabledToast", { email: user.email }));
    } catch (err) {
      refused(err);
    }
  }

  async function reset(user: AdminUser) {
    try {
      const answer = await resetPassword(user.id);
      put(answer.user);
      setTemporary(answer);
    } catch (err) {
      refused(err);
    }
  }

  function ask(next: Confirm) {
    setConfirm(next);
    setConfirming(true);
  }

  function confirmed() {
    if (!confirm) return;
    if (confirm.kind === "disable") void setDisabled(confirm.user, true);
    else void reset(confirm.user);
  }

  if (state.kind === "loading") {
    return (
      <div className="flex flex-col gap-4" aria-busy>
        <Skeleton className="h-8 w-32" />
        <Skeleton className="h-64 w-full" />
      </div>
    );
  }

  if (state.kind === "failed") {
    return (
      <div className="flex flex-col items-start gap-4">
        <p className="text-muted-foreground">{t("loadFailed")}</p>
        <Button variant="outline" onClick={retry}>
          {t("retry")}
        </Button>
      </div>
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
              <TableHead>{t("email")}</TableHead>
              <TableHead>{t("role")}</TableHead>
              <TableHead className="hidden sm:table-cell">{t("created")}</TableHead>
              <TableHead className="w-12">
                <span className="sr-only">{t("actions")}</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {state.users.map((user) => {
              const self = user.id === me.id;
              return (
                <TableRow key={user.id} className={user.disabled_at ? "text-muted-foreground" : undefined}>
                  <TableCell>
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="truncate">{user.email}</span>
                      {self && <Badge variant="secondary">{t("you")}</Badge>}
                      {user.disabled_at && <Badge variant="outline">{t("disabled")}</Badge>}
                    </div>
                  </TableCell>
                  <TableCell>{t(`roles.${user.role}`)}</TableCell>
                  <TableCell className="hidden sm:table-cell">
                    {format.dateTime(new Date(user.created_at), { dateStyle: "medium" })}
                  </TableCell>
                  <TableCell className="text-right">
                    {!self && (
                      <UserActions
                        user={user}
                        onRole={(role) => void setRole(user, role)}
                        onEnable={() => void setDisabled(user, false)}
                        onDisable={() => ask({ kind: "disable", user })}
                        onReset={() => ask({ kind: "reset", user })}
                      />
                    )}
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      </div>

      <CreateUserDialog
        open={creating}
        onOpenChange={setCreating}
        onCreated={(answer) => {
          setCreating(false);
          put(answer.user);
          setTemporary(answer);
        }}
      />

      <AlertDialog open={confirming} onOpenChange={setConfirming}>
        <AlertDialogContent>
          {confirm && (
            <>
              <AlertDialogHeader>
                <AlertDialogTitle>
                  {t(confirm.kind === "disable" ? "disableTitle" : "resetTitle", { email: confirm.user.email })}
                </AlertDialogTitle>
                <AlertDialogDescription>
                  {t(confirm.kind === "disable" ? "disableDescription" : "resetDescription")}
                </AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>{t("cancel")}</AlertDialogCancel>
                <AlertDialogAction variant={confirm.kind === "disable" ? "destructive" : "default"} onClick={confirmed}>
                  {t(confirm.kind === "disable" ? "disable" : "resetPassword")}
                </AlertDialogAction>
              </AlertDialogFooter>
            </>
          )}
        </AlertDialogContent>
      </AlertDialog>

      <TemporaryPasswordDialog answer={temporary} onClose={() => setTemporary(null)} />
    </div>
  );
}

type UserActionsProps = {
  user: AdminUser;
  onRole: (role: Role) => void;
  onEnable: () => void;
  onDisable: () => void;
  onReset: () => void;
};

function UserActions({ user, onRole, onEnable, onDisable, onReset }: UserActionsProps) {
  const t = useTranslations("Users");

  // Not modal, so the confirm dialog an item opens gets the focus and the
  // pointer back when the menu closes.
  return (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon-sm" aria-label={t("actionsFor", { email: user.email })}>
          <MoreHorizontalIcon />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="min-w-52">
        {user.role === "admin" ? (
          <DropdownMenuItem onSelect={() => onRole("member")}>
            <UserIcon />
            {t("makeMember")}
          </DropdownMenuItem>
        ) : (
          <DropdownMenuItem onSelect={() => onRole("admin")}>
            <ShieldIcon />
            {t("makeAdmin")}
          </DropdownMenuItem>
        )}
        <DropdownMenuItem onSelect={onReset}>
          <KeyRoundIcon />
          {t("resetPassword")}
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        {user.disabled_at ? (
          <DropdownMenuItem onSelect={onEnable}>
            <UserCheckIcon />
            {t("enable")}
          </DropdownMenuItem>
        ) : (
          <DropdownMenuItem variant="destructive" onSelect={onDisable}>
            <UserXIcon />
            {t("disable")}
          </DropdownMenuItem>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
