"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { SendIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useEffect, useState } from "react";
import { FormProvider, useForm, useWatch, type Resolver } from "react-hook-form";
import { toast } from "sonner";
import { z } from "zod";

import { SwitchField, TextInputField } from "@/components/monitors/fields";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet, FieldTitle } from "@/components/ui/field";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { fieldErrors } from "@/lib/api";
import {
  channelBaseSchema,
  createChannel,
  listChannelTypes,
  testConfig,
  updateChannel,
  type Channel,
  type ChannelInput,
} from "@/lib/notifications";

import { CHANNEL_TYPES, channelType, useChannelTypeText } from "./types";

type Values = z.infer<typeof channelBaseSchema> & { config: Record<string, unknown> };

const BASE_FIELDS = ["name", "type", "is_default", "enabled"] as const;

function initialValues(channel: Channel | null): Values {
  if (channel) {
    return {
      name: channel.name,
      type: channel.type,
      is_default: channel.is_default,
      enabled: channel.enabled,
      config: channelType(channel.type)?.fromConfig(channel.config) ?? channel.config,
    };
  }
  const def = CHANNEL_TYPES[0];
  return { name: "", type: def.type, is_default: false, enabled: true, config: def.newConfig() };
}

// The schema follows the chosen type, so its config is checked with the
// type's own schema.
const resolver: Resolver<Values> = (values, context, options) => {
  const def = channelType(values.type);
  const schema = channelBaseSchema.extend({ config: def?.configSchema ?? z.record(z.string(), z.unknown()) });
  return (zodResolver(schema) as unknown as Resolver<Values>)(values, context, options);
};

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  // The channel to edit, or null to add one.
  channel: Channel | null;
  onSaved: (channel: Channel, created: boolean) => void;
};

// Adds or edits a notification channel. The fields under the type picker
// come from the chosen type (see components/notifications/types).
export function ChannelDialog({ open, onOpenChange, channel, onSaved }: Props) {
  const t = useTranslations("ChannelDialog");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[calc(100dvh-2rem)] flex-col gap-0 p-0 sm:max-w-xl">
        <DialogHeader className="border-b p-5">
          <DialogTitle>{channel ? t("editTitle", { name: channel.name }) : t("createTitle")}</DialogTitle>
          <DialogDescription>{channel ? t("editDescription") : t("createDescription")}</DialogDescription>
        </DialogHeader>
        {/* The dialog unmounts its content when closed, so every opening starts from the channel as stored. */}
        <ChannelForm key={channel?.id ?? "new"} channel={channel} onSaved={onSaved} />
      </DialogContent>
    </Dialog>
  );
}

function ChannelForm({ channel, onSaved }: Pick<Props, "channel" | "onSaved">) {
  const t = useTranslations("ChannelDialog");
  const typeText = useChannelTypeText();
  const form = useForm<Values>({ resolver, defaultValues: initialValues(channel) });
  const type = useWatch({ control: form.control, name: "type" });
  const def = channelType(type);
  const [testing, setTesting] = useState(false);
  // The types the backend can't use yet, such as email before the SMTP
  // settings are filled in. Only a new channel picks a type.
  const [unavailable, setUnavailable] = useState<ReadonlySet<string>>(new Set());

  useEffect(() => {
    if (channel !== null) return;
    let live = true;
    listChannelTypes()
      .then((types) => {
        if (live) setUnavailable(new Set(types.filter((info) => !info.available).map((info) => info.type)));
      })
      // Without the list every type stays open; the backend still refuses
      // one that isn't available, with the reason.
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [channel]);

  function pickType(next: string) {
    const nextDef = channelType(next);
    if (!nextDef) return;
    form.setValue("type", next);
    form.setValue("config", nextDef.newConfig());
    form.clearErrors("config");
  }

  // Puts the backend's field errors on the matching fields and returns the
  // messages that have no field of their own, such as one about the config
  // as a whole.
  function placeErrors(fields: Record<string, string>): string[] {
    const names: string[] = [...BASE_FIELDS, ...(def?.configFields.map((f) => `config.${f}`) ?? [])];
    const rest: string[] = [];
    let focused = false;
    for (const [name, message] of Object.entries(fields)) {
      if (!names.includes(name)) {
        rest.push(message);
        continue;
      }
      form.setError(name as keyof Values, { type: "server", message }, { shouldFocus: !focused });
      focused = true;
    }
    return rest;
  }

  // Sends the test message to the settings in the form, before saving. On an
  // edit, a secret left empty is the saved one. A failure shows the
  // backend's error as it is.
  async function sendTest() {
    if (!def || !(await form.trigger("config"))) return;
    setTesting(true);
    try {
      const result = await testConfig(def.type, def.toConfig(form.getValues("config")), channel?.id);
      if (result.ok) {
        toast.success(t("testSent"));
        return;
      }
      const rest = result.fields ? placeErrors(result.fields) : [];
      toast.error(t("testError"), { description: [result.error, ...rest].join(" ") });
    } catch {
      toast.error(t("testFailed"));
    } finally {
      setTesting(false);
    }
  }

  async function submit(values: Values) {
    if (!def) return;
    const input: ChannelInput = {
      name: values.name.trim(),
      type: values.type,
      config: def.toConfig(values.config),
      is_default: values.is_default,
      enabled: values.enabled,
    };
    try {
      const saved = channel ? await updateChannel(channel.id, input) : await createChannel(input);
      toast.success(t(channel ? "saved" : "created", { name: saved.name }));
      onSaved(saved, channel === null);
    } catch (err) {
      const fields = fieldErrors(err);
      const rest = placeErrors(fields);
      if (rest.length > 0) toast.error(rest.join(" "));
      else if (Object.keys(fields).length === 0) toast.error(t("saveFailed"));
    }
  }

  return (
    <FormProvider {...form}>
      <form onSubmit={form.handleSubmit(submit)} noValidate className="flex min-h-0 flex-1 flex-col">
        <div className="flex min-h-0 flex-1 flex-col gap-8 overflow-y-auto p-5">
          {channel === null && (
            <FieldSet>
              <FieldLegend variant="label">{t("type")}</FieldLegend>
              <RadioGroup value={type} onValueChange={pickType} className="grid-cols-1 sm:grid-cols-2">
                {CHANNEL_TYPES.map((d) => {
                  const off = unavailable.has(d.type);
                  return (
                    <FieldLabel key={d.type} htmlFor={`channel-type-${d.type}`}>
                      <Field orientation="horizontal" data-disabled={off || undefined}>
                        <d.icon className="size-4 shrink-0 text-muted-foreground" />
                        <FieldContent>
                          <FieldTitle>{typeText.name(d.type)}</FieldTitle>
                          <FieldDescription>
                            {off ? typeText.unavailable(d.type) || t("typeUnavailable") : typeText.description(d.type)}
                          </FieldDescription>
                        </FieldContent>
                        <RadioGroupItem value={d.type} id={`channel-type-${d.type}`} disabled={off} />
                      </Field>
                    </FieldLabel>
                  );
                })}
              </RadioGroup>
            </FieldSet>
          )}

          <TextInputField name="name" label={t("name")} placeholder={t("namePlaceholder")} />

          {def ? <def.Fields channel={channel} /> : <p className="text-sm text-muted-foreground">{t("unknownType", { type })}</p>}

          <FieldGroup>
            <SwitchField name="enabled" label={t("enabled")} description={t("enabledDescription")} />
            <SwitchField name="is_default" label={t("isDefault")} description={t("isDefaultDescription")} />
          </FieldGroup>
        </div>
        <DialogFooter className="m-0 flex-row justify-between sm:justify-between">
          <Button type="button" variant="outline" disabled={!def || testing} onClick={() => void sendTest()}>
            <SendIcon />
            {t("test")}
          </Button>
          <div className="flex gap-2">
            <DialogClose asChild>
              <Button type="button" variant="outline">
                {t("cancel")}
              </Button>
            </DialogClose>
            <Button type="submit" disabled={!def || form.formState.isSubmitting}>
              {channel ? t("save") : t("create")}
            </Button>
          </div>
        </DialogFooter>
      </form>
    </FormProvider>
  );
}
