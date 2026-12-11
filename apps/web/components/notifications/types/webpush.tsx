"use client";

import { BellRingIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useEffect, useState } from "react";
import { Controller, useFormContext } from "react-hook-form";
import { z } from "zod";

import { useErrorText } from "@/components/form-field";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Skeleton } from "@/components/ui/skeleton";
import { pushApi, type PushRecipient } from "@/lib/push";

import type { ChannelTypeDef } from "./registry";

// Type "webpush" (internal/push): sends every alert as a push notification
// to the devices of the people picked. Nobody picked means every admin, as
// they are when the alert goes out. People turn push on per device on
// their account page.

// The backend's limit.
const MAX_USERS = 100;

const configSchema = z.object({
  user_ids: z.array(z.number().int()).max(MAX_USERS, "tooManyPushUsers"),
});

type WebPushConfig = z.infer<typeof configSchema>;

function userIds(config: Record<string, unknown>): number[] {
  return Array.isArray(config.user_ids) ? config.user_ids.filter((id): id is number => typeof id === "number") : [];
}

type Recipients = { kind: "loading" } | { kind: "failed" } | { kind: "ready"; users: PushRecipient[] };

function WebPushFields() {
  const t = useTranslations("WebPushChannel");
  const errorText = useErrorText();
  const { control } = useFormContext<{ config: WebPushConfig }>();
  const [recipients, setRecipients] = useState<Recipients>({ kind: "loading" });

  useEffect(() => {
    let live = true;
    pushApi.recipients().then(
      (users) => live && setRecipients({ kind: "ready", users }),
      () => live && setRecipients({ kind: "failed" }),
    );
    return () => {
      live = false;
    };
  }, []);

  return (
    <FieldSet>
      <FieldLegend variant="label">{t("sendTo")}</FieldLegend>
      <FieldDescription>{t("sendToDescription")}</FieldDescription>
      {recipients.kind === "loading" && <Skeleton className="h-10 w-full" />}
      {recipients.kind === "failed" && <p className="text-sm text-muted-foreground">{t("usersFailed")}</p>}
      {recipients.kind === "ready" && (
        <Controller
          control={control}
          name="config.user_ids"
          render={({ field, fieldState }) => {
            const message = errorText(fieldState.error);
            const picked = new Set(field.value);
            return (
              <FieldGroup data-slot="checkbox-group" className="gap-3">
                {recipients.users.map((user) => {
                  const id = `push-user-${user.id}`;
                  return (
                    <Field key={user.id} orientation="horizontal">
                      <Checkbox
                        id={id}
                        checked={picked.has(user.id)}
                        onCheckedChange={(on) =>
                          field.onChange(on === true ? [...field.value, user.id] : field.value.filter((v) => v !== user.id))
                        }
                      />
                      <FieldContent>
                        <FieldLabel htmlFor={id} className="flex-wrap font-normal">
                          <span className="truncate">{user.email}</span>
                          {user.role === "admin" && <Badge variant="secondary">{t("admin")}</Badge>}
                          <span className="text-muted-foreground">{t("devices", { count: user.devices })}</span>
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

export const webpush: ChannelTypeDef<WebPushConfig> = {
  type: "webpush",
  icon: BellRingIcon,
  configSchema,
  newConfig: () => ({ user_ids: [] }),
  fromConfig: (config) => ({ user_ids: userIds(config) }),
  toConfig: (v) => ({ user_ids: v.user_ids }),
  configFields: ["user_ids"],
  Fields: WebPushFields,
  // Only ids are stored, so the list shows how many people.
  target: (config, t) => {
    const count = userIds(config).length;
    return count === 0 ? t("webpush.allAdmins") : t("webpush.people", { count });
  },
};
