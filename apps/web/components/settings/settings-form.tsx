"use client";

import { CheckCircle2Icon, XCircleIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useId, useState } from "react";
import { Controller, useForm, type Control } from "react-hook-form";
import { toast } from "sonner";

import { applyFieldErrors, useErrorText } from "@/components/form-field";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Autocomplete } from "@/components/ui/autocomplete";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { LOCALE_NAMES, type Locale } from "@/i18n/config";
import { errorCode, fieldErrors } from "@/lib/api";
import {
  initialValues,
  settingsPayload,
  type FormValues,
  type SettingInfo,
  type SettingValue,
  type TestResult,
} from "@/lib/settings";

type SettingsFormProps = {
  settings: SettingInfo[];
  // Starting values for empty settings, such as this page's address for the
  // public URL. They count as changes, so saving sends them.
  suggestions?: Record<string, SettingValue>;
  // Sends the payload; a 422 answer's `fields` go on the inputs.
  save: (payload: Record<string, SettingValue | null>) => Promise<unknown>;
  onSaved?: () => void;
  // Called with any other failed save or test. Return true when handled,
  // otherwise a toast says it didn't work.
  onError?: (err: unknown) => boolean;
  tests?: string[];
  test?: (name: string) => Promise<TestResult>;
  submitLabel?: string;
  // Shows where each setting's value comes from: its default or a saved
  // value. Settings from .env always show their badge.
  showSource?: boolean;
  // More buttons next to the submit button, such as Skip.
  children?: React.ReactNode;
};

// One form for a group of settings: the inputs follow each setting's type,
// and settings set by .env are read-only with a "from .env" badge. Give it a
// new key to start over with new settings.
export function SettingsForm({
  settings,
  suggestions,
  save,
  onSaved,
  onError,
  tests = [],
  test,
  submitLabel,
  showSource = false,
  children,
}: SettingsFormProps) {
  const t = useTranslations("SettingsForm");
  const form = useForm<FormValues>({ defaultValues: initialValues(settings, suggestions) });
  const [testing, setTesting] = useState<string | null>(null);
  const [results, setResults] = useState<Record<string, TestResult>>({});

  function failed(err: unknown) {
    if (!onError?.(err)) toast.error(t("failed"));
  }

  // Returns whether the values were saved.
  async function store(values: FormValues): Promise<boolean> {
    try {
      await save(settingsPayload(settings, values));
      form.reset(values);
      return true;
    } catch (err) {
      const keys = settings.map((s) => s.key);
      if (applyFieldErrors(err, form.setError, keys)) return false;
      const other = Object.entries(fieldErrors(err));
      if (other.length > 0) toast.error(other.map(([key, message]) => `${key}: ${message}`).join("\n"));
      else failed(err);
      return false;
    }
  }

  async function submit(values: FormValues) {
    if (await store(values)) onSaved?.();
  }

  // Tests run against the stored settings, so unsaved changes are saved first.
  async function runTest(name: string) {
    if (!test) return;
    setTesting(name);
    try {
      const values = form.getValues();
      if (Object.keys(settingsPayload(settings, values)).length > 0 && !(await store(values))) return;
      const result = await test(name);
      setResults((r) => ({ ...r, [name]: result }));
    } catch (err) {
      if (errorCode(err) === "test_not_ready" || errorCode(err) === "admin_required") {
        const error = errorCode(err) === "admin_required" ? t("testNeedsAdmin") : t("testNotReady");
        setResults((r) => ({ ...r, [name]: { ok: false, error } }));
      } else {
        failed(err);
      }
    } finally {
      setTesting(null);
    }
  }

  return (
    <form onSubmit={form.handleSubmit(submit)} noValidate>
      <FieldGroup>
        {settings.map((info) => (
          <SettingField key={info.key} info={info} control={form.control} showSource={showSource} />
        ))}

        {test && tests.length > 0 && (
          <div className="flex flex-col gap-3">
            {tests.map((name) => (
              <TestButton
                key={name}
                name={name}
                result={results[name]}
                busy={testing === name}
                disabled={testing !== null || form.formState.isSubmitting}
                onClick={() => runTest(name)}
              />
            ))}
          </div>
        )}

        <div className="flex flex-wrap items-center gap-2">
          <Button type="submit" disabled={form.formState.isSubmitting || testing !== null}>
            {submitLabel ?? t("save")}
          </Button>
          {children}
        </div>
      </FieldGroup>
    </form>
  );
}

// Labels and descriptions live under "SettingFields.<key>", option labels
// under "SettingFields.<key>.options.<option>". A setting without one shows
// its key, an option its value.
function useSettingText() {
  const t = useTranslations("SettingFields");
  // The keys come from the backend at run time, so they can't be typed.
  const has = t.has as (key: string) => boolean;
  const translate = t as unknown as (key: string) => string;
  return {
    label: (key: string) => (has(`${key}.label`) ? translate(`${key}.label`) : key),
    description: (key: string) => (has(`${key}.description`) ? translate(`${key}.description`) : undefined),
    testLabel: (name: string) => (has(`tests.${name}`) ? translate(`tests.${name}`) : undefined),
    option: (key: string, option: SettingValue) => {
      if (key === "default_language" && typeof option === "string" && option in LOCALE_NAMES) {
        return LOCALE_NAMES[option as Locale];
      }
      return has(`${key}.options.${option}`) ? translate(`${key}.options.${option}`) : String(option);
    },
  };
}

// Lists to pick from while typing, for settings with many valid values.
function suggestionList(key: string): string[] | undefined {
  if (key === "time_zone" && typeof Intl.supportedValuesOf === "function") return Intl.supportedValuesOf("timeZone");
  return undefined;
}

type SettingFieldProps = { info: SettingInfo; control: Control<FormValues>; showSource: boolean };

function SettingField({ info, control, showSource }: SettingFieldProps) {
  const t = useTranslations("SettingsForm");
  const text = useSettingText();
  const errorText = useErrorText();
  const id = useId();
  const label = text.label(info.key);
  const description = text.description(info.key);
  const list = suggestionList(info.key);

  let badge: React.ReactNode = null;
  if (info.locked) {
    badge = (
      <Badge variant="secondary" title={t("fromEnvHint", { env: info.env })}>
        {t("fromEnv")}
      </Badge>
    );
  } else if (showSource) {
    badge = (
      <Badge variant="outline" title={info.source === "db" ? t("savedHint") : t("defaultHint")}>
        {info.source === "db" ? t("saved") : t("default")}
      </Badge>
    );
  }

  return (
    <Controller
      control={control}
      name={info.key}
      render={({ field, fieldState }) => {
        const message = errorText(fieldState.error);
        const describedBy = [description && `${id}-description`, message && `${id}-error`].filter(Boolean).join(" ");
        const common = {
          id,
          disabled: info.locked,
          "aria-invalid": fieldState.invalid || undefined,
          "aria-describedby": describedBy || undefined,
        };

        if (typeof info.value === "boolean") {
          return (
            <Field orientation="horizontal" data-invalid={fieldState.invalid || undefined}>
              <Switch
                {...common}
                checked={field.value === true}
                onCheckedChange={field.onChange}
                onBlur={field.onBlur}
                ref={field.ref}
              />
              <FieldContent>
                <FieldLabel htmlFor={id} className="gap-2">
                  {label} {badge}
                </FieldLabel>
                {description && <FieldDescription id={`${id}-description`}>{description}</FieldDescription>}
                {message && <FieldError id={`${id}-error`}>{message}</FieldError>}
              </FieldContent>
            </Field>
          );
        }

        return (
          <Field data-invalid={fieldState.invalid || undefined}>
            <FieldLabel htmlFor={id} className="gap-2">
              {label} {badge}
            </FieldLabel>
            {info.options ? (
              <Select name={field.name} value={String(field.value)} onValueChange={field.onChange} disabled={info.locked}>
                <SelectTrigger {...common} className="w-full" ref={field.ref} onBlur={field.onBlur}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {info.options.map((option) => (
                    <SelectItem key={String(option)} value={String(option)}>
                      {text.option(info.key, option)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            ) : list ? (
              <Autocomplete
                {...common}
                name={field.name}
                value={String(field.value)}
                onValueChange={field.onChange}
                onBlur={field.onBlur}
                ref={field.ref}
                suggestions={list}
                placeholder={String(info.default)}
                spellCheck={false}
              />
            ) : (
              <Input
                {...common}
                {...field}
                value={String(field.value)}
                type={info.secret ? "password" : typeof info.value === "number" ? "number" : "text"}
                autoComplete={info.secret ? "new-password" : "off"}
                placeholder={
                  info.secret && info.value !== "" ? t("secretKept", { mask: String(info.value) }) : String(info.default)
                }
              />
            )}
            {description && <FieldDescription id={`${id}-description`}>{description}</FieldDescription>}
            {message && <FieldError id={`${id}-error`}>{message}</FieldError>}
          </Field>
        );
      }}
    />
  );
}

type TestButtonProps = {
  name: string;
  result?: TestResult;
  busy: boolean;
  disabled: boolean;
  onClick: () => void;
};

function TestButton({ name, result, busy, disabled, onClick }: TestButtonProps) {
  const t = useTranslations("SettingsForm");
  const text = useSettingText();

  return (
    <div className="flex flex-col gap-1.5">
      <Button type="button" variant="outline" className="self-start" disabled={disabled} onClick={onClick}>
        {busy ? t("testing") : (text.testLabel(name) ?? t("test", { name }))}
      </Button>
      {result && (
        <p role="status" className="flex items-center gap-1.5 text-sm">
          {result.ok ? (
            <>
              <CheckCircle2Icon className="size-4 text-success" aria-hidden />
              {t("testOk")}
            </>
          ) : (
            <>
              <XCircleIcon className="size-4 text-destructive" aria-hidden />
              <span>{t("testFailed", { error: result.error })}</span>
            </>
          )}
        </p>
      )}
    </div>
  );
}
