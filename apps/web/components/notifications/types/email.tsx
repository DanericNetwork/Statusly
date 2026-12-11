"use client";

import { MailIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { z } from "zod";

import { TextareaField } from "@/components/monitors/fields";
import { FieldGroup } from "@/components/ui/field";

import type { ChannelTypeDef } from "./registry";

// Type "email" (internal/notify/email): mails every alert to one or more
// addresses through the SMTP settings from setup. A new email channel can be
// added only once email is set up; the dialog explains that until then.

// The backend's limits.
const MAX_RECIPIENTS = 20;
const MAX_ADDRESS = 254;

// The addresses in the form's text: one per line, or split by commas,
// semicolons or spaces.
function parseRecipients(text: string): string[] {
  return text.split(/[\s,;]+/).filter((s) => s !== "");
}

const configSchema = z.object({
  to: z
    .string()
    .refine((s) => parseRecipients(s).length > 0, "recipientsRequired")
    .refine((s) => parseRecipients(s).length <= MAX_RECIPIENTS, "tooManyRecipients")
    .refine((s) => parseRecipients(s).every((a) => a.length <= MAX_ADDRESS && z.email().safeParse(a).success), "recipientsInvalid")
    .refine((s) => {
      const list = parseRecipients(s).map((a) => a.toLowerCase());
      return new Set(list).size === list.length;
    }, "recipientsTwice"),
});

type EmailConfig = z.infer<typeof configSchema>;

function recipients(config: Record<string, unknown>): string[] {
  return Array.isArray(config.to) ? config.to.filter((s): s is string => typeof s === "string") : [];
}

function EmailFields() {
  const t = useTranslations("EmailChannel");

  return (
    <FieldGroup>
      <TextareaField name="config.to" label={t("to")} description={t("toDescription")} placeholder="ops@example.com" />
    </FieldGroup>
  );
}

export const email: ChannelTypeDef<EmailConfig> = {
  type: "email",
  icon: MailIcon,
  configSchema,
  newConfig: () => ({ to: "" }),
  fromConfig: (config) => ({ to: recipients(config).join("\n") }),
  toConfig: (v) => ({ to: parseRecipients(v.to) }),
  configFields: ["to"],
  Fields: EmailFields,
  target: (config) => {
    const [first, ...rest] = recipients(config);
    if (!first) return "";
    return rest.length > 0 ? `${first} +${rest.length}` : first;
  },
};
