// The notification channels API (internal/notification) and a monitor's
// delivery log: the typed client, its types, and the form schema for the
// settings every channel shares. Each type's own config form lives in
// components/notifications/types/. Schema messages are keys under
// "FormErrors" in the message files.

import { z } from "zod";

import { request } from "./api";
import { change } from "./session";

// A channel as the API returns it. Secrets in config are masked.
export type Channel = {
  id: number;
  name: string;
  type: string;
  config: Record<string, unknown>;
  is_default: boolean;
  enabled: boolean;
  created_at: string;
  updated_at: string;
};

// A POST body, and a PATCH body; a PATCH may leave fields out.
export type ChannelInput = {
  name: string;
  type: string;
  config: Record<string, unknown>;
  is_default: boolean;
  enabled: boolean;
};

// The answer of a test. A failed test is a normal answer, with the
// channel's error; `fields` comes with an invalid config.
export type TestResult = { ok: true } | { ok: false; error: string; fields?: Record<string, string> };

export type DeliveryStatus = "pending" | "retrying" | "sent" | "failed";

// One notification in GET /api/monitors/{id}/notifications: an event of the
// monitor sent to one channel, and how its sends went. last_error is the
// latest failed try's, also once a retry succeeded.
export type Delivery = {
  id: number;
  event: string;
  channel: { id: number; name: string; type: string };
  status: DeliveryStatus;
  attempts: number;
  created_at: string;
  sent_at: string | null;
  next_attempt_at: string | null;
  last_error: string | null;
};

// A page of deliveries, newest first; `next` is the `before` of the page
// after it, or null on the last page.
export type DeliveriesPage = { notifications: Delivery[]; next: string | null };

// Matches the backend's limit in internal/notification.
const MAX_NAME_LENGTH = 100;

// The settings every channel has. A type's form adds `config` to it.
export const channelBaseSchema = z.object({
  name: z.string().trim().min(1, "channelNameRequired").max(MAX_NAME_LENGTH, "channelNameTooLong"),
  type: z.string().min(1, "channelTypeRequired"),
  is_default: z.boolean(),
  enabled: z.boolean(),
});

// A channel type the backend has, and whether a new channel may use it:
// email isn't available until the SMTP settings are filled in.
export type ChannelTypeInfo = { type: string; available: boolean };

export async function listChannelTypes(): Promise<ChannelTypeInfo[]> {
  return (await request<{ types: ChannelTypeInfo[] }>("GET", "/api/notifications/types")).types;
}

export async function listChannels(): Promise<Channel[]> {
  return (await request<{ channels: Channel[] }>("GET", "/api/notifications/channels")).channels;
}

// A 422 has `fields`, with config problems under "config.<setting>".
export async function createChannel(input: ChannelInput): Promise<Channel> {
  return (await change<{ channel: Channel }>("POST", "/api/notifications/channels", input)).channel;
}

// A secret left out of the config is kept.
export async function updateChannel(id: number, input: Partial<ChannelInput>): Promise<Channel> {
  return (await change<{ channel: Channel }>("PATCH", `/api/notifications/channels/${id}`, input)).channel;
}

export async function deleteChannel(id: number): Promise<void> {
  await change<null>("DELETE", `/api/notifications/channels/${id}`);
}

// Sends the test message to a saved channel as stored.
export async function testChannel(id: number): Promise<TestResult> {
  return change<TestResult>("POST", `/api/notifications/channels/${id}/test`);
}

// Sends the test message to the settings in a form. With channelId, a secret
// left out is the saved channel's, so an edit can be tested before saving.
export async function testConfig(type: string, config: Record<string, unknown>, channelId?: number): Promise<TestResult> {
  return change<TestResult>("POST", "/api/notifications/test", {
    type,
    config,
    ...(channelId !== undefined ? { channel_id: channelId } : {}),
  });
}

export async function monitorNotifications(monitorId: number, before: string | null = null): Promise<DeliveriesPage> {
  const query = before ? `?before=${encodeURIComponent(before)}` : "";
  return request<DeliveriesPage>("GET", `/api/monitors/${monitorId}/notifications${query}`);
}
