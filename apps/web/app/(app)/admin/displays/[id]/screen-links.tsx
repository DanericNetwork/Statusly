"use client";

import { CopyIcon, ExternalLinkIcon, KeyRoundIcon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";
import { useEffect, useEffectEvent, useId, useState } from "react";
import { toast } from "sonner";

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
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ApiError } from "@/lib/api";
import {
  createDisplayToken,
  listDisplayTokens,
  MAX_TOKEN_LABEL_LENGTH,
  MAX_TOKENS,
  publicDisplayPath,
  revokeDisplayToken,
  tokenDisplayPath,
  type Display,
  type DisplayAccess,
  type DisplayToken,
} from "@/lib/displays";

// What ScreenLinks shows the links of: a display or a rotation, with its
// token API.
export type LinkTarget = {
  kind: "display" | "rotation";
  // Names the target: a new one loads its tokens afresh.
  id: number;
  access: DisplayAccess;
  publicPath: string;
  tokenPath: (secret: string) => string;
  list: () => Promise<DisplayToken[]>;
  create: (label: string) => Promise<{ token: DisplayToken; secret: string }>;
  revoke: (tokenId: number) => Promise<void>;
};

// The links screens open a display by: its public link while it is public,
// and its display tokens, one per screen, each with a label.
export function ScreenLinks({ display }: { display: Display }) {
  return (
    <TokenLinks
      target={{
        kind: "display",
        id: display.id,
        access: display.access,
        publicPath: publicDisplayPath(display.slug),
        tokenPath: tokenDisplayPath,
        list: () => listDisplayTokens(display.id),
        create: (label) => createDisplayToken(display.id, label),
        revoke: (tokenId) => revokeDisplayToken(display.id, tokenId),
      }}
    />
  );
}

// The links screens open a display or a rotation by: its public link while
// it is public, and its tokens, one per screen, each with a label. A token
// is shown once, when it is made; revoking one stops its screen at once.
// This sits inside an editor's form but has no form of its own, so nothing
// here submits it: it saves on its own.
export function TokenLinks({ target }: { target: LinkTarget }) {
  const t = useTranslations("ScreenLinks");
  const [tokens, setTokens] = useState<DisplayToken[] | "loading" | "failed">("loading");
  const [made, setMade] = useState<{ label: string; url: string } | null>(null);
  const rotation = target.kind === "rotation";
  // Bumped to load the tokens again.
  const [attempt, setAttempt] = useState(0);
  const list = useEffectEvent(() => target.list());

  useEffect(() => {
    list().then(setTokens, () => setTokens("failed"));
  }, [target.id, attempt]);
  const load = () => setAttempt((n) => n + 1);

  const isPublic = target.access === "public";

  return (
    <div className="flex flex-col gap-8">
      {isPublic && (
        <FieldSet>
          <FieldLegend>{t("publicLink")}</FieldLegend>
          <FieldDescription>{t(rotation ? "rotationPublicLinkDescription" : "publicLinkDescription")}</FieldDescription>
          <CopyField label={t("publicLink")} path={target.publicPath} />
        </FieldSet>
      )}
      <FieldSet>
        <FieldLegend>{t("tokens")}</FieldLegend>
        <FieldDescription>
          {rotation
            ? t(isPublic ? "rotationTokensPublicDescription" : "rotationTokensDescription")
            : t(isPublic ? "tokensPublicDescription" : "tokensDescription")}
        </FieldDescription>
        {made && (
          <Alert>
            <KeyRoundIcon />
            <AlertTitle>{t("madeTitle", { label: made.label })}</AlertTitle>
            <AlertDescription className="flex flex-col gap-3">
              <p>{t("madeDescription")}</p>
              <CopyField label={t("madeLink")} path={made.url} />
              <Button type="button" variant="outline" size="sm" className="self-start" onClick={() => setMade(null)}>
                {t("done")}
              </Button>
            </AlertDescription>
          </Alert>
        )}
        <NewToken
          create={target.create}
          rotation={rotation}
          full={Array.isArray(tokens) && tokens.length >= MAX_TOKENS}
          onMade={(token, secret) => {
            setTokens((old) => (Array.isArray(old) ? [...old, token] : old));
            setMade({ label: token.label, url: target.tokenPath(secret) });
          }}
        />
        <TokenList
          revoke={target.revoke}
          rotation={rotation}
          tokens={tokens}
          onRetry={() => {
            setTokens("loading");
            load();
          }}
          onRevoked={(id) => setTokens((old) => (Array.isArray(old) ? old.filter((tok) => tok.id !== id) : old))}
        />
      </FieldSet>
    </div>
  );
}

function absolute(path: string): string {
  return typeof window === "undefined" ? path : `${window.location.origin}${path}`;
}

function CopyField({ label, path }: { label: string; path: string }) {
  const t = useTranslations("ScreenLinks");
  const id = useId();
  const url = absolute(path);

  async function copy() {
    try {
      await navigator.clipboard.writeText(url);
      toast.success(t("copied"));
    } catch {
      toast.error(t("copyFailed"));
    }
  }

  return (
    <Field>
      <FieldLabel htmlFor={id} className="sr-only">
        {label}
      </FieldLabel>
      <div className="flex items-start gap-2">
        <Input id={id} readOnly value={url} className="font-mono text-xs" onFocus={(e) => e.currentTarget.select()} />
        <Button type="button" variant="outline" size="icon" aria-label={t("copy", { what: label })} onClick={() => void copy()}>
          <CopyIcon />
        </Button>
        <Button type="button" variant="outline" size="icon" aria-label={t("open", { what: label })} asChild>
          <a href={path} target="_blank" rel="noreferrer">
            <ExternalLinkIcon />
          </a>
        </Button>
      </div>
    </Field>
  );
}

function NewToken({
  create: make,
  rotation,
  full,
  onMade,
}: {
  create: LinkTarget["create"];
  rotation: boolean;
  full: boolean;
  onMade: (token: DisplayToken, secret: string) => void;
}) {
  const t = useTranslations("ScreenLinks");
  const id = useId();
  const [label, setLabel] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function create() {
    const trimmed = label.trim();
    if (trimmed === "") {
      setError(t("labelRequired"));
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const { token, secret } = await make(trimmed);
      setLabel("");
      onMade(token, secret);
    } catch (err) {
      if (err instanceof ApiError && err.status === 422) setError(t("labelInvalid", { max: MAX_TOKEN_LABEL_LENGTH }));
      else if (err instanceof ApiError && err.status === 409) setError(t(rotation ? "rotationTooMany" : "tooMany", { max: MAX_TOKENS }));
      else toast.error(t("createFailed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Field data-invalid={error !== null || undefined}>
      <FieldLabel htmlFor={id}>{t("label")}</FieldLabel>
      <div className="flex items-start gap-2">
        <Input
          id={id}
          value={label}
          maxLength={MAX_TOKEN_LABEL_LENGTH}
          placeholder={t("labelPlaceholder")}
          aria-invalid={error !== null || undefined}
          onChange={(e) => setLabel(e.target.value)}
          onKeyDown={(e) => {
            // Enter makes the link rather than saving the editor's form.
            if (e.key === "Enter") {
              e.preventDefault();
              void create();
            }
          }}
        />
        <Button type="button" variant="outline" disabled={busy || full} onClick={() => void create()}>
          {t("create")}
        </Button>
      </div>
      {error && <FieldError>{error}</FieldError>}
      {full && !error && <FieldDescription>{t(rotation ? "rotationTooMany" : "tooMany", { max: MAX_TOKENS })}</FieldDescription>}
    </Field>
  );
}

function TokenList({
  revoke: drop,
  rotation,
  tokens,
  onRetry,
  onRevoked,
}: {
  revoke: LinkTarget["revoke"];
  rotation: boolean;
  tokens: DisplayToken[] | "loading" | "failed";
  onRetry: () => void;
  onRevoked: (id: number) => void;
}) {
  const t = useTranslations("ScreenLinks");
  const format = useFormatter();
  const [revoking, setRevoking] = useState<DisplayToken | null>(null);

  if (tokens === "loading") return <Skeleton className="h-24 w-full" />;
  if (tokens === "failed") {
    return (
      <div className="flex items-center gap-3">
        <p className="text-sm text-muted-foreground">{t("loadFailed")}</p>
        <Button type="button" variant="outline" size="sm" onClick={onRetry}>
          {t("retry")}
        </Button>
      </div>
    );
  }
  if (tokens.length === 0) return <p className="text-sm text-muted-foreground">{t("none")}</p>;

  const when = (at: string) => format.dateTime(new Date(at), { dateStyle: "medium", timeStyle: "short" });

  async function revoke(token: DisplayToken) {
    try {
      await drop(token.id);
      onRevoked(token.id);
      toast.success(t("revoked", { label: token.label }));
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) onRevoked(token.id);
      else toast.error(t("revokeFailed"));
    }
  }

  return (
    <>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t("label")}</TableHead>
            <TableHead>{t("created")}</TableHead>
            <TableHead>{t("lastUsed")}</TableHead>
            <TableHead>
              <span className="sr-only">{t("actions")}</span>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {tokens.map((token) => (
            <TableRow key={token.id}>
              <TableCell className="font-medium">{token.label}</TableCell>
              <TableCell>{when(token.created_at)}</TableCell>
              <TableCell>{token.last_used_at ? when(token.last_used_at) : t("never")}</TableCell>
              <TableCell className="text-right">
                <Button type="button" variant="outline" size="sm" onClick={() => setRevoking(token)}>
                  {t("revoke")}
                </Button>
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <AlertDialog open={revoking !== null} onOpenChange={(open) => !open && setRevoking(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("revokeTitle", { label: revoking?.label ?? "" })}</AlertDialogTitle>
            <AlertDialogDescription>{t(rotation ? "rotationRevokeDescription" : "revokeDescription")}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("cancel")}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                if (revoking) void revoke(revoking);
              }}
            >
              {t("revoke")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
