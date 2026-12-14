"use client";

import { EyeIcon, EyeOffIcon, KeyRoundIcon, LinkIcon, LockIcon, TriangleAlertIcon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";
import { useEffect, useId, useState } from "react";
import { toast } from "sonner";

import { CopyField } from "@/components/copy-field";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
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
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { ApiError, errorCode, fieldErrors } from "@/lib/api";
import {
  createStatusPagePassword,
  deleteStatusPagePassword,
  generatePassword,
  listStatusPagePasswords,
  MAX_PAGE_PASSWORD_LENGTH,
  MAX_PASSWORD_LABEL_LENGTH,
  MAX_PASSWORDS,
  MIN_PAGE_PASSWORD_LENGTH,
  statusPagePasswordPath,
  statusPageShareLink,
  type StatusPage,
  type StatusPagePassword,
} from "@/lib/status-pages";

type Passwords = StatusPagePassword[] | "loading" | "failed";

// The passwords visitors open a protected page with, each with a label,
// and a share link for each that opens the page without typing it. page is
// the page as saved: its slug makes the links, and its protection decides
// which warning shows. This sits inside the editor's form but has no form
// of its own, so nothing here submits it: it saves on its own.
export function PagePasswords({ page }: { page: StatusPage }) {
  const t = useTranslations("StatusPagePasswords");
  const [passwords, setPasswords] = useState<Passwords>("loading");
  const [made, setMade] = useState<StatusPagePassword | null>(null);
  // Bumped to load the passwords again.
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    listStatusPagePasswords(page.id).then(setPasswords, () => setPasswords("failed"));
  }, [page.id, attempt]);

  const list = Array.isArray(passwords) ? passwords : null;

  return (
    <FieldSet>
      <FieldLegend>{t("title")}</FieldLegend>
      <FieldDescription>{t("description")}</FieldDescription>
      {list && page.password_protected && list.length === 0 && (
        <Alert variant="destructive">
          <TriangleAlertIcon />
          <AlertTitle>{t("noPasswords")}</AlertTitle>
        </Alert>
      )}
      {list && !page.password_protected && list.length > 0 && (
        <Alert>
          <LockIcon />
          <AlertTitle>{t("notProtected")}</AlertTitle>
          <AlertDescription>{t("notProtectedDescription")}</AlertDescription>
        </Alert>
      )}
      {made && (
        <Alert>
          <KeyRoundIcon />
          <AlertTitle>{t("madeTitle", { label: made.label })}</AlertTitle>
          <AlertDescription className="flex flex-col gap-3">
            <p>{t("madeDescription")}</p>
            <CopyField label={t("shareLink")} path={statusPagePasswordPath(page.slug, made.password)} />
            <Button type="button" variant="outline" size="sm" className="self-start" onClick={() => setMade(null)}>
              {t("done")}
            </Button>
          </AlertDescription>
        </Alert>
      )}
      <NewPassword
        pageId={page.id}
        existing={list ?? []}
        full={list !== null && list.length >= MAX_PASSWORDS}
        onMade={(password) => {
          setPasswords((old) => (Array.isArray(old) ? [...old, password] : old));
          setMade(password);
        }}
      />
      <PasswordList
        page={page}
        passwords={passwords}
        onRetry={() => {
          setPasswords("loading");
          setAttempt((n) => n + 1);
        }}
        onDeleted={(id) => {
          setPasswords((old) => (Array.isArray(old) ? old.filter((p) => p.id !== id) : old));
          setMade((m) => (m?.id === id ? null : m));
        }}
      />
    </FieldSet>
  );
}

type Errors = { label?: string; password?: string; form?: string };

function NewPassword({
  pageId,
  existing,
  full,
  onMade,
}: {
  pageId: number;
  existing: StatusPagePassword[];
  full: boolean;
  onMade: (password: StatusPagePassword) => void;
}) {
  const t = useTranslations("StatusPagePasswords");
  const labelId = useId();
  const passwordId = useId();
  const [label, setLabel] = useState("");
  const [password, setPassword] = useState("");
  const [errors, setErrors] = useState<Errors>({});
  const [busy, setBusy] = useState(false);

  // The backend's rules, checked here first to say what is wrong in the
  // visitor's language.
  function check(): Errors {
    const found: Errors = {};
    if (label.trim() === "") found.label = t("labelRequired");
    if (password.length < MIN_PAGE_PASSWORD_LENGTH || password.length > MAX_PAGE_PASSWORD_LENGTH) {
      found.password = t("passwordLength", { min: MIN_PAGE_PASSWORD_LENGTH, max: MAX_PAGE_PASSWORD_LENGTH });
    } else if (password.trim() !== password) found.password = t("passwordSpaces");
    else if (existing.some((p) => p.password === password)) found.password = t("passwordTaken");
    return found;
  }

  async function create() {
    const found = check();
    setErrors(found);
    if (Object.keys(found).length > 0) return;
    setBusy(true);
    try {
      const made = await createStatusPagePassword(pageId, { label: label.trim(), password });
      setLabel("");
      setPassword("");
      onMade(made);
    } catch (err) {
      if (err instanceof ApiError && err.status === 422) {
        const fields = fieldErrors(err);
        setErrors(fields.label || fields.password ? { label: fields.label, password: fields.password } : { form: err.message });
      } else if (errorCode(err) === "too_many_passwords") setErrors({ form: t("tooMany", { max: MAX_PASSWORDS }) });
      else toast.error(t("createFailed"));
    } finally {
      setBusy(false);
    }
  }

  // Enter adds the password rather than saving the editor's form.
  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === "Enter") {
      e.preventDefault();
      void create();
    }
  };

  return (
    <div className="flex flex-col gap-3">
      <div className="grid gap-3">
        <Field data-invalid={errors.label !== undefined || undefined}>
          <FieldLabel htmlFor={labelId}>{t("label")}</FieldLabel>
          <Input
            id={labelId}
            value={label}
            maxLength={MAX_PASSWORD_LABEL_LENGTH}
            placeholder={t("labelPlaceholder")}
            aria-invalid={errors.label !== undefined || undefined}
            onChange={(e) => setLabel(e.target.value)}
            onKeyDown={onKeyDown}
          />
          {errors.label && <FieldError>{errors.label}</FieldError>}
        </Field>
        <Field data-invalid={errors.password !== undefined || undefined}>
          <FieldLabel htmlFor={passwordId}>{t("password")}</FieldLabel>
          <div className="flex items-start gap-2">
            {/* Members see the passwords anyway, so it is shown as typed,
                and the browser isn't asked to save it. */}
            <Input
              id={passwordId}
              value={password}
              maxLength={MAX_PAGE_PASSWORD_LENGTH}
              autoComplete="off"
              spellCheck={false}
              className="font-mono"
              aria-invalid={errors.password !== undefined || undefined}
              onChange={(e) => setPassword(e.target.value)}
              onKeyDown={onKeyDown}
            />
            <Button type="button" variant="outline" onClick={() => setPassword(generatePassword())}>
              {t("generate")}
            </Button>
          </div>
          {errors.password && <FieldError>{errors.password}</FieldError>}
        </Field>
      </div>
      <div className="flex flex-wrap items-center gap-3">
        <Button type="button" variant="outline" disabled={busy || full} onClick={() => void create()}>
          {t("add")}
        </Button>
        {errors.form ? (
          <p role="alert" className="text-sm text-destructive">
            {errors.form}
          </p>
        ) : (
          full && <p className="text-sm text-muted-foreground">{t("tooMany", { max: MAX_PASSWORDS })}</p>
        )}
      </div>
    </div>
  );
}

function PasswordList({
  page,
  passwords,
  onRetry,
  onDeleted,
}: {
  page: StatusPage;
  passwords: Passwords;
  onRetry: () => void;
  onDeleted: (id: number) => void;
}) {
  const t = useTranslations("StatusPagePasswords");
  const format = useFormatter();
  const [shown, setShown] = useState<ReadonlySet<number>>(new Set());
  const [deleting, setDeleting] = useState<StatusPagePassword | null>(null);

  if (passwords === "loading") return <Skeleton className="h-24 w-full" />;
  if (passwords === "failed") {
    return (
      <div className="flex items-center gap-3">
        <p className="text-sm text-muted-foreground">{t("loadFailed")}</p>
        <Button type="button" variant="outline" size="sm" onClick={onRetry}>
          {t("retry")}
        </Button>
      </div>
    );
  }
  if (passwords.length === 0) return <p className="text-sm text-muted-foreground">{t("none")}</p>;

  const when = (at: string) => format.dateTime(new Date(at), { dateStyle: "medium", timeStyle: "short" });

  function toggle(id: number) {
    setShown((old) => {
      const next = new Set(old);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  }

  async function copyLink(password: StatusPagePassword) {
    try {
      await navigator.clipboard.writeText(statusPageShareLink(window.location.origin, page.slug, password.password));
      toast.success(t("linkCopied", { label: password.label }));
    } catch {
      toast.error(t("copyFailed"));
    }
  }

  async function remove(password: StatusPagePassword) {
    try {
      await deleteStatusPagePassword(page.id, password.id);
      onDeleted(password.id);
      toast.success(t("deleted", { label: password.label }));
    } catch (err) {
      // Already gone.
      if (err instanceof ApiError && err.status === 404) onDeleted(password.id);
      else toast.error(t("deleteFailed"));
    }
  }

  // A list rather than a table: the editor's column is narrow beside the
  // preview, so each row wraps instead of scrolling sideways.
  return (
    <>
      <ul className="divide-y rounded-md border">
        {passwords.map((password) => {
          const visible = shown.has(password.id);
          return (
            <li key={password.id} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-3 py-2.5">
              <div className="min-w-0">
                <p className="truncate text-sm font-medium">{password.label}</p>
                <p className="text-xs text-muted-foreground">
                  {t("created")}: {when(password.created_at)} · {t("lastUsed")}:{" "}
                  {password.last_used_at ? when(password.last_used_at) : t("never")}
                </p>
              </div>
              <div className="flex items-center gap-2">
                <span className="font-mono text-xs break-all">{visible ? password.password : "••••••••"}</span>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t(visible ? "hide" : "show", { label: password.label })}
                  aria-pressed={visible}
                  onClick={() => toggle(password.id)}
                >
                  {visible ? <EyeOffIcon /> : <EyeIcon />}
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="icon-sm"
                  aria-label={t("copyLink", { label: password.label })}
                  onClick={() => void copyLink(password)}
                >
                  <LinkIcon />
                </Button>
                <Button type="button" variant="outline" size="sm" onClick={() => setDeleting(password)}>
                  {t("delete")}
                </Button>
              </div>
            </li>
          );
        })}
      </ul>
      <AlertDialog open={deleting !== null} onOpenChange={(open) => !open && setDeleting(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("deleteTitle", { label: deleting?.label ?? "" })}</AlertDialogTitle>
            <AlertDialogDescription>{t("deleteDescription")}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("cancel")}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                if (deleting) void remove(deleting);
              }}
            >
              {t("delete")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
