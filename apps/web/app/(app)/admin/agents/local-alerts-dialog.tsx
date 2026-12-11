"use client";

import { BellIcon, TriangleAlertIcon } from "lucide-react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { useEffect, useState } from "react";
import { Controller, FormProvider, useForm } from "react-hook-form";
import { toast } from "sonner";

import { applyFieldErrors, useErrorText } from "@/components/form-field";
import { SwitchField } from "@/components/monitors/fields";
import { channelType, useChannelTypeText } from "@/components/notifications/types";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Skeleton } from "@/components/ui/skeleton";
import { updateAgent, type Agent } from "@/lib/agents";
import { listChannels, type Channel } from "@/lib/notifications";

type Values = Pick<Agent, "allow_local_alerts" | "local_alert_channel_ids">;

type ChannelsState = { kind: "loading" } | { kind: "failed" } | { kind: "ready"; channels: Channel[] };

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  // The agent whose local alerts are set. It stays while the dialog animates
  // out.
  agent: Agent | null;
  onSaved: (agent: Agent) => void;
};

// Turns an agent's local alerts on or off and picks their channels. With
// local alerts on, the agent holds copies of these channels' secrets, so the
// dialog says so before anything is saved.
export function LocalAlertsDialog({ open, onOpenChange, agent, onSaved }: Props) {
  const t = useTranslations("Agents");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent showCloseButton={false} className="flex max-h-[calc(100dvh-2rem)] flex-col gap-0 p-0 sm:max-w-lg">
        {agent && (
          <>
            <DialogHeader className="border-b p-5">
              <DialogTitle>{t("localAlertsTitle", { name: agent.name })}</DialogTitle>
              <DialogDescription>{t("localAlertsDescription")}</DialogDescription>
            </DialogHeader>
            <LocalAlertsForm key={agent.id} agent={agent} onSaved={onSaved} />
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}

function LocalAlertsForm({ agent, onSaved }: Pick<Props, "onSaved"> & { agent: Agent }) {
  const t = useTranslations("Agents");
  const form = useForm<Values>({
    defaultValues: { allow_local_alerts: agent.allow_local_alerts, local_alert_channel_ids: agent.local_alert_channel_ids },
  });
  const [channels, setChannels] = useState<ChannelsState>({ kind: "loading" });

  useEffect(() => {
    let live = true;
    listChannels().then(
      (list) => live && setChannels({ kind: "ready", channels: [...list].sort((a, b) => a.name.localeCompare(b.name)) }),
      () => live && setChannels({ kind: "failed" }),
    );
    return () => {
      live = false;
    };
  }, []);

  async function submit(values: Values) {
    // On with no channel, the agent would have nowhere to send its alerts.
    if (values.allow_local_alerts && values.local_alert_channel_ids.length === 0) {
      form.setError("local_alert_channel_ids", { message: t("localAlertsChannelsRequired") }, { shouldFocus: true });
      return;
    }
    try {
      const saved = await updateAgent(agent.id, values);
      toast.success(t("localAlertsSaved", { name: saved.name }));
      onSaved(saved);
    } catch (err) {
      if (!applyFieldErrors(err, form.setError, ["allow_local_alerts", "local_alert_channel_ids"])) {
        toast.error(t("failed"));
      }
    }
  }

  return (
    <FormProvider {...form}>
      <form onSubmit={form.handleSubmit(submit)} noValidate className="flex min-h-0 flex-1 flex-col">
        <div className="flex min-h-0 flex-1 flex-col gap-6 overflow-y-auto p-5">
          <Alert variant="warning">
            <TriangleAlertIcon />
            <AlertTitle>{t("localAlertsWarningTitle")}</AlertTitle>
            <AlertDescription>{t("localAlertsWarning")}</AlertDescription>
          </Alert>
          <FieldGroup>
            <SwitchField
              name="allow_local_alerts"
              label={t("localAlertsEnabled")}
              description={t("localAlertsEnabledDescription")}
            />
          </FieldGroup>
          <ChannelsField state={channels} />
        </div>
        <DialogFooter className="m-0">
          <DialogClose asChild>
            <Button type="button" variant="outline">
              {t("cancel")}
            </Button>
          </DialogClose>
          <Button type="submit" disabled={form.formState.isSubmitting}>
            {t("save")}
          </Button>
        </DialogFooter>
      </form>
    </FormProvider>
  );
}

// One checkbox per notification channel. A channel that is turned off can be
// picked, but the agent sends nothing to it until it is turned on.
function ChannelsField({ state }: { state: ChannelsState }) {
  const t = useTranslations("Agents");
  const typeText = useChannelTypeText();
  const errorText = useErrorText();

  return (
    <FieldSet>
      <FieldLegend>{t("localAlertChannels")}</FieldLegend>
      <FieldDescription>{t("localAlertChannelsDescription")}</FieldDescription>
      {state.kind === "loading" && <Skeleton className="h-10 w-full" />}
      {state.kind === "failed" && <p className="text-sm text-muted-foreground">{t("localAlertChannelsFailed")}</p>}
      {state.kind === "ready" && state.channels.length === 0 && (
        <p className="text-sm text-muted-foreground">
          {t.rich("localAlertNoChannels", {
            link: (chunks) => (
              <Link href="/notifications" className="underline underline-offset-4 hover:text-foreground">
                {chunks}
              </Link>
            ),
          })}
        </p>
      )}
      {state.kind === "ready" && state.channels.length > 0 && (
        <Controller<Values, "local_alert_channel_ids">
          name="local_alert_channel_ids"
          render={({ field, fieldState }) => {
            const message = errorText(fieldState.error);
            const picked = new Set(field.value);
            return (
              <FieldGroup data-slot="checkbox-group" className="gap-3" data-invalid={fieldState.invalid || undefined}>
                {state.channels.map((channel, i) => {
                  const Icon = channelType(channel.type)?.icon ?? BellIcon;
                  const id = `local-alert-channel-${channel.id}`;
                  return (
                    <Field key={channel.id} orientation="horizontal">
                      <Checkbox
                        id={id}
                        ref={i === 0 ? field.ref : undefined}
                        checked={picked.has(channel.id)}
                        aria-invalid={fieldState.invalid || undefined}
                        onCheckedChange={(on) =>
                          field.onChange(on === true ? [...field.value, channel.id] : field.value.filter((v) => v !== channel.id))
                        }
                      />
                      <FieldContent>
                        <FieldLabel htmlFor={id} className="font-normal">
                          <Icon className="size-4 text-muted-foreground" aria-hidden />
                          {channel.name}
                          <span className="text-muted-foreground">{typeText.name(channel.type)}</span>
                          {!channel.enabled && <Badge variant="outline">{t("localAlertChannelOff")}</Badge>}
                        </FieldLabel>
                      </FieldContent>
                    </Field>
                  );
                })}
                {message && <FieldError>{message}</FieldError>}
              </FieldGroup>
            );
          }}
        />
      )}
    </FieldSet>
  );
}
