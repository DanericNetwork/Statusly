import type { LucideIcon } from "lucide-react";
import type { ComponentType } from "react";
import type { z } from "zod";

import type { Monitor } from "@/lib/monitors";

// One monitor type in the editor and on the dashboard. A type is one file in
// this folder that exports its definition; list it in MONITOR_TYPES
// (./index.ts) and add its name and description under "MonitorTypes" in the
// message files.
//
// C is the type's `config` as the form holds it, which may differ from the
// API's config (headers as lines of text, for example). The methods convert
// between the two.
export type MonitorTypeDef<C extends Record<string, unknown> = Record<string, unknown>> = {
  // The backend's type name, such as "http".
  type: string;
  icon: LucideIcon;
  // Set for a type whose results are pushed to the monitor's push URL (the
  // backend's check.Pushed) rather than checked. Its monitors have a push
  // token, and the editor hides the timeout, which doesn't apply to them.
  pushed?: boolean;
  // Set for a type that checks the server it runs on (the backend's
  // check.AgentOnly), such as its Docker containers. Its monitors run from
  // an agent: the editor offers the type only when there is one, and
  // leaves "This server" out of "Run from".
  agentOnly?: boolean;
  configSchema: z.ZodType<C>;
  // The form's config for a new monitor.
  newConfig(): C;
  // The form's config for a stored monitor. Secrets arrive masked.
  fromConfig(config: Record<string, unknown>): C;
  // The config to send. A secret left empty is left out, so the backend
  // keeps the stored one.
  toConfig(values: C): Record<string, unknown>;
  // The config settings the backend may send field errors for, as
  // "config.<setting>" paths of the form.
  configFields: readonly string[];
  // The type's form fields, under "config." in the form. monitor is the one
  // being edited, or null for a new one. onMonitorChange takes a monitor
  // changed outside the form, such as by a new push token.
  Fields: ComponentType<{ monitor: Monitor | null; onMonitorChange: (monitor: Monitor) => void }>;
  // What the monitor checks, in a few words, such as its URL.
  target(config: Record<string, unknown>): string;
};
