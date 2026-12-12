"use client";

import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { useCallback, useEffect, useEffectEvent, useState } from "react";
import { toast } from "sonner";

import { SettingsForm } from "@/components/settings/settings-form";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { ApiError, errorCode } from "@/lib/api";
import { retryAfterMinutes } from "@/lib/auth";
import {
  createAdmin,
  finishSetup,
  forgetToken,
  getOverview,
  getSetupStatus,
  runTest,
  saveStep,
  skipStep,
  STEP_ADMIN,
  STEP_REVIEW,
  STEP_SITE,
  STEP_TOKEN,
  storedToken,
  storeToken,
  type Overview,
  type SetupStatus,
  type StepView,
} from "@/lib/setup";

import { AdminForm } from "./admin-form";
import { RestoreFlow } from "./restore-flow";
import { ReviewStep } from "./review-step";
import { StatusDot, useStatusText, useStepLabel } from "./step-status";
import { TokenChecks, TokenForm } from "./token-step";
import { TransferFlow } from "./transfer-flow";

type State =
  | { kind: "loading" }
  | { kind: "token"; error?: string }
  | { kind: "locked"; minutes: number }
  | { kind: "ready"; token: string; overview: Overview; active: string }
  // Restore from an export file, or transfer straight from another server.
  | { kind: "restore"; token: string; via: "file" | "transfer" };

function status(err: unknown): number | undefined {
  return err instanceof ApiError ? err.status : undefined;
}

// The /setup wizard: the token, then each step in order. Each step saves on
// its own, so a reload resumes at the backend's current step.
export function SetupWizard() {
  const t = useTranslations("Setup");
  const router = useRouter();
  const [state, setState] = useState<State>({ kind: "loading" });
  const [tokenFromEnv, setTokenFromEnv] = useState(false);

  // Sends the browser home once setup is finished: /setup is gone then.
  const leave = useCallback(() => router.replace("/"), [router]);

  // Handles the answers that end the wizard's access: a wrong token, too
  // many wrong tokens, or setup already finished. Returns true if it did.
  const lost = useCallback(
    (err: unknown): boolean => {
      switch (status(err)) {
        case 401:
          forgetToken();
          setState({ kind: "token", error: t("token.expired") });
          return true;
        case 429:
          setState({ kind: "locked", minutes: retryAfterMinutes(err as ApiError) });
          return true;
        case 404:
          forgetToken();
          leave();
          return true;
      }
      return false;
    },
    [leave, t],
  );

  // Picks up where setup stands, with the stored token if there is one.
  const resume = useEffectEvent(async (setup: SetupStatus | null, alive: () => boolean) => {
    if (setup?.completed) return leave();
    setTokenFromEnv(setup?.token_from_env ?? false);

    const token = storedToken();
    if (!token) return setState({ kind: "token" });
    try {
      const overview = await getOverview(token);
      if (alive()) setState({ kind: "ready", token, overview, active: overview.current_step });
    } catch (err) {
      if (alive() && !lost(err)) setState({ kind: "token", error: t("token.failed") });
    }
  });

  useEffect(() => {
    let cancelled = false;
    getSetupStatus()
      .catch(() => null)
      .then((setup) => {
        if (!cancelled) resume(setup, () => !cancelled);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  async function enterToken(token: string): Promise<string | undefined> {
    try {
      const overview = await getOverview(token);
      storeToken(token);
      setState({ kind: "ready", token, overview, active: STEP_TOKEN });
      return undefined;
    } catch (err) {
      if (status(err) === 401) return t("token.invalid");
      if (lost(err)) return undefined;
      return t("token.failed");
    }
  }

  if (state.kind === "loading") return null;

  if (state.kind === "restore") {
    const { token, via } = state;
    const Flow = via === "transfer" ? TransferFlow : RestoreFlow;
    const texts = via === "transfer" ? "transfer" : "restore";
    return (
      <Card>
        <CardHeader>
          <CardTitle className="text-lg">{t(`${texts}.title`)}</CardTitle>
          <CardDescription>{t(`${texts}.description`)}</CardDescription>
        </CardHeader>
        <CardContent>
          <Flow
            token={token}
            lost={lost}
            onBack={async () => {
              try {
                const overview = await getOverview(token);
                setState({ kind: "ready", token, overview, active: STEP_TOKEN });
              } catch (err) {
                if (!lost(err)) toast.error(t("failed"));
              }
            }}
            onDone={() => {
              forgetToken();
              router.replace("/login");
            }}
          />
        </CardContent>
      </Card>
    );
  }

  if (state.kind !== "ready") {
    return (
      <Card>
        <CardHeader>
          <CardTitle className="text-lg">{t("title")}</CardTitle>
          <CardDescription>{t("description")}</CardDescription>
        </CardHeader>
        <CardContent>
          {state.kind === "locked" ? (
            <div className="flex flex-col gap-4">
              <p className="text-sm text-destructive">{t("token.locked", { minutes: state.minutes })}</p>
              <Button variant="outline" className="self-start" onClick={() => setState({ kind: "token" })}>
                {t("token.tryAgain")}
              </Button>
            </div>
          ) : (
            <TokenForm key={state.error ?? ""} tokenFromEnv={tokenFromEnv} error={state.error} onSubmit={enterToken} />
          )}
        </CardContent>
      </Card>
    );
  }

  return <Steps state={state} setState={setState} lost={lost} leave={leave} />;
}

type StepsProps = {
  state: Extract<State, { kind: "ready" }>;
  setState: (state: State) => void;
  lost: (err: unknown) => boolean;
  leave: () => void;
};

function Steps({ state, setState, lost, leave }: StepsProps) {
  const t = useTranslations("Setup");
  const label = useStepLabel();
  const statusText = useStatusText();
  const { token, overview, active } = state;
  const steps = overview.steps;
  const step = steps.find((s) => s.name === active) ?? steps[0];

  function go(name: string, next: Overview = overview) {
    setState({ kind: "ready", token, overview: next, active: name });
  }

  function after(name: string) {
    const i = steps.findIndex((s) => s.name === name);
    return steps[Math.min(i + 1, steps.length - 1)].name;
  }

  // Reloads every step's light after a change and moves on.
  async function advance(from: string) {
    try {
      go(after(from), await getOverview(token));
    } catch (err) {
      if (!lost(err)) toast.error(t("failed"));
    }
  }

  async function skip(name: string) {
    try {
      await skipStep(token, name);
      await advance(name);
    } catch (err) {
      if (!lost(err)) toast.error(t("failed"));
    }
  }

  async function finish() {
    try {
      await finishSetup(token);
      forgetToken();
      leave();
    } catch (err) {
      if (errorCode(err) === "setup_incomplete") {
        toast.error(t("review.incomplete"));
        const next = await getOverview(token).catch(() => overview);
        go(STEP_REVIEW, next);
      } else if (!lost(err)) {
        toast.error(t("failed"));
      }
    }
  }

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-xl font-medium tracking-tight">{t("title")}</h1>
        <p className="text-sm text-muted-foreground">{t("description")}</p>
      </div>

      <nav aria-label={t("stepsLabel")}>
        <ol className="flex flex-wrap gap-1">
          {steps.map((s, i) => (
            <li key={s.name}>
              <Button
                variant={s.name === step.name ? "outline" : "ghost"}
                size="sm"
                aria-current={s.name === step.name ? "step" : undefined}
                onClick={() => go(s.name)}
              >
                <StatusDot status={s.status} />
                <span>
                  {i + 1}. {label(s.name)}
                </span>
                <span className="sr-only">({statusText(s)})</span>
              </Button>
            </li>
          ))}
        </ol>
      </nav>

      <Card>
        <CardHeader>
          <CardTitle className="text-lg">{label(step.name)}</CardTitle>
          <StepDescription name={step.name} />
        </CardHeader>
        <CardContent>
          <StepBody
            step={step}
            steps={steps}
            token={token}
            lost={lost}
            onNext={() => go(after(step.name))}
            onSaved={() => advance(step.name)}
            onSkip={() => skip(step.name)}
            onEdit={(name) => go(name)}
            onFinish={finish}
            onRestore={(via) => setState({ kind: "restore", token, via })}
          />
        </CardContent>
      </Card>
    </div>
  );
}

function StepDescription({ name }: { name: string }) {
  const t = useTranslations("Setup.stepDescriptions");
  const has = t.has as (key: string) => boolean;
  const translate = t as unknown as (key: string) => string;
  const fallback = useTranslations("Setup")("integrationDescription");
  return <CardDescription>{has(name) ? translate(name) : fallback}</CardDescription>;
}

type StepBodyProps = {
  step: StepView;
  steps: StepView[];
  token: string;
  lost: (err: unknown) => boolean;
  onNext: () => void;
  onSaved: () => void;
  onSkip: () => void;
  onEdit: (step: string) => void;
  onFinish: () => Promise<void>;
  onRestore: (via: "file" | "transfer") => void;
};

function StepBody({ step, steps, token, lost, onNext, onSaved, onSkip, onEdit, onFinish, onRestore }: StepBodyProps) {
  const t = useTranslations("Setup");

  switch (step.name) {
    case STEP_TOKEN:
      return step.checks ? (
        <TokenChecks
          checks={step.checks}
          onContinue={onNext}
          onRestore={() => onRestore("file")}
          onTransfer={() => onRestore("transfer")}
        />
      ) : null;

    case STEP_ADMIN:
      if (step.status === "green") {
        return (
          <div className="flex flex-col gap-4">
            <p className="text-sm text-muted-foreground">{t("admin.done")}</p>
            <Button className="self-start" onClick={onNext}>
              {t("continue")}
            </Button>
          </div>
        );
      }
      return (
        <AdminForm
          save={(values) => createAdmin(token, values)}
          onSaved={onSaved}
          onError={(err) => {
            if (errorCode(err) !== "admin_exists") return lost(err);
            onSaved();
            return true;
          }}
        />
      );

    case STEP_REVIEW:
      return <ReviewStep steps={steps} onEdit={onEdit} onFinish={onFinish} />;
  }

  return (
    <SettingsForm
      key={step.name}
      settings={step.settings ?? []}
      suggestions={step.name === STEP_SITE ? { public_url: window.location.origin } : undefined}
      save={(settings) => saveStep(token, step.name, settings)}
      onSaved={onSaved}
      onError={lost}
      tests={step.tests}
      test={(name) => runTest(token, name)}
      submitLabel={t("saveAndContinue")}
    >
      {step.optional && (
        <Button type="button" variant="ghost" onClick={onSkip}>
          {t("skip")}
        </Button>
      )}
    </SettingsForm>
  );
}
