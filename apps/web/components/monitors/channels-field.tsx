"use client";

import { BellIcon } from "lucide-react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { Controller, useFormContext } from "react-hook-form";

import { useErrorText } from "@/components/form-field";
import { channelType, useChannelTypeText } from "@/components/notifications/types";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Skeleton } from "@/components/ui/skeleton";
import type { Channel } from "@/lib/notifications";

export type ChannelsState = { kind: "loading" } | { kind: "failed" } | { kind: "ready"; channels: Channel[] };

// The monitor editor's channel picker: one checkbox per notification
// channel, under "channel_ids" in the form. A channel that is turned off
// can be picked, but gets no alerts until it is turned on.
export function ChannelsField({ state }: { state: ChannelsState }) {
  const t = useTranslations("MonitorEditor");
  const typeText = useChannelTypeText();
  const errorText = useErrorText();
  const { control } = useFormContext<{ channel_ids: number[] }>();

  return (
    <FieldSet>
      <FieldLegend>{t("notifications")}</FieldLegend>
      <FieldDescription>{t("notificationsDescription")}</FieldDescription>
      {state.kind === "loading" && <Skeleton className="h-10 w-full" />}
      {state.kind === "failed" && <p className="text-sm text-muted-foreground">{t("channelsFailed")}</p>}
      {state.kind === "ready" && state.channels.length === 0 && (
        <p className="text-sm text-muted-foreground">
          {t.rich("noChannels", {
            link: (chunks) => (
              <Link href="/notifications" className="underline underline-offset-4 hover:text-foreground">
                {chunks}
              </Link>
            ),
          })}
        </p>
      )}
      {state.kind === "ready" && state.channels.length > 0 && (
        <Controller
          control={control}
          name="channel_ids"
          render={({ field, fieldState }) => {
            const message = errorText(fieldState.error);
            const picked = new Set(field.value);
            return (
              <FieldGroup data-slot="checkbox-group" className="gap-3">
                {state.channels.map((channel) => {
                  const Icon = channelType(channel.type)?.icon ?? BellIcon;
                  const id = `channel-${channel.id}`;
                  return (
                    <Field key={channel.id} orientation="horizontal">
                      <Checkbox
                        id={id}
                        checked={picked.has(channel.id)}
                        onCheckedChange={(on) =>
                          field.onChange(on === true ? [...field.value, channel.id] : field.value.filter((v) => v !== channel.id))
                        }
                      />
                      <FieldContent>
                        <FieldLabel htmlFor={id} className="font-normal">
                          <Icon className="size-4 text-muted-foreground" aria-hidden />
                          {channel.name}
                          <span className="sr-only">({typeText.name(channel.type)})</span>
                          {channel.is_default && <Badge variant="secondary">{t("channelDefault")}</Badge>}
                          {!channel.enabled && <Badge variant="outline">{t("channelOff")}</Badge>}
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
