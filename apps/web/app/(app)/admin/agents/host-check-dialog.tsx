"use client";

import { useTranslations } from "next-intl";
import { Controller, FormProvider, useForm, useWatch } from "react-hook-form";
import { toast } from "sonner";

import { applyFieldErrors, useErrorText } from "@/components/form-field";
import { NumberField, SelectField, SwitchField, TextInputField } from "@/components/monitors/fields";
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
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import {
  compareLocations,
  MASTER,
  updateAgent,
  type Agent,
  type HostCheckInput,
  type HostCheckMethod,
} from "@/lib/agents";

// The form's field names match the backend's ("host_check.address"), so
// its field errors land on the matching field.
type Values = {
  enabled: boolean;
  host_check: {
    method: HostCheckMethod;
    address: string;
    port: number;
    url: string;
    expected_status: number;
    locations: string[];
  };
};

const FIELDS = [
  "host_check.method",
  "host_check.address",
  "host_check.port",
  "host_check.url",
  "host_check.expected_status",
  "host_check.locations",
] as const;

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  // The agent whose host check is set. It stays while the dialog animates
  // out.
  agent: Agent | null;
  // Every agent, for the other places the host can be checked from.
  agents: readonly Agent[];
  onSaved: (agent: Agent) => void;
};

// Turns "publicly reachable" on or off for an agent and says how its host
// is checked from outside: ping, a TCP port or an HTTP URL, from this server
// and optionally other agents. When the agent stops reporting, that check
// tells a server that is down from an agent that stopped.
export function HostCheckDialog({ open, onOpenChange, agent, agents, onSaved }: Props) {
  const t = useTranslations("HostCheck");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent showCloseButton={false} className="flex max-h-[calc(100dvh-2rem)] flex-col gap-0 p-0 sm:max-w-lg">
        {agent && (
          <>
            <DialogHeader className="border-b p-5">
              <DialogTitle>{t("title", { name: agent.name })}</DialogTitle>
              <DialogDescription>{t("description")}</DialogDescription>
            </DialogHeader>
            <HostCheckForm key={agent.id} agent={agent} agents={agents} onSaved={onSaved} />
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}

function defaults(agent: Agent): Values {
  const h = agent.host_check;
  return {
    enabled: h !== null,
    host_check: {
      method: h?.method ?? "ping",
      // A new check starts from the address the agent last called from.
      address: h?.address ?? agent.last_ip ?? "",
      port: h?.port ?? 22,
      url: h?.url ?? "",
      expected_status: h?.expected_status ?? 200,
      locations: h?.locations ?? [MASTER],
    },
  };
}

function HostCheckForm({ agent, agents, onSaved }: Pick<Props, "agents" | "onSaved"> & { agent: Agent }) {
  const t = useTranslations("HostCheck");
  const form = useForm<Values>({ defaultValues: defaults(agent) });
  const enabled = useWatch({ control: form.control, name: "enabled" });
  const method = useWatch({ control: form.control, name: "host_check.method" });

  // Only what the backend needs; it checks the rest.
  function problems(h: Values["host_check"]): [(typeof FIELDS)[number], string][] {
    const out: [(typeof FIELDS)[number], string][] = [];
    if (h.method !== "http" && h.address.trim() === "") out.push(["host_check.address", t("addressRequired")]);
    if (h.method === "tcp" && !(h.port >= 1 && h.port <= 65535)) out.push(["host_check.port", t("portInvalid")]);
    if (h.method === "http" && h.url.trim() === "") out.push(["host_check.url", t("urlRequired")]);
    if (h.method === "http" && !(h.expected_status >= 100 && h.expected_status <= 599)) {
      out.push(["host_check.expected_status", t("statusInvalid")]);
    }
    if (h.locations.length === 0) out.push(["host_check.locations", t("locationsRequired")]);
    return out;
  }

  async function submit(values: Values) {
    let input: HostCheckInput | null = null;
    if (values.enabled) {
      const h = values.host_check;
      const found = problems(h);
      found.forEach(([name, message], i) => form.setError(name, { message }, { shouldFocus: i === 0 }));
      if (found.length > 0) return;
      input = { method: h.method, address: h.address.trim(), locations: [...h.locations].sort(compareLocations) };
      if (h.method === "tcp") input.port = h.port;
      if (h.method === "http") {
        input.url = h.url.trim();
        input.expected_status = h.expected_status;
      }
    }
    try {
      const saved = await updateAgent(agent.id, { host_check: input });
      toast.success(t("saved", { name: saved.name }));
      onSaved(saved);
    } catch (err) {
      if (!applyFieldErrors(err, form.setError, FIELDS)) toast.error(t("failed"));
    }
  }

  const methods = [
    { value: "ping", label: t("methods.ping") },
    { value: "tcp", label: t("methods.tcp") },
    { value: "http", label: t("methods.http") },
  ] as const;

  return (
    <FormProvider {...form}>
      <form onSubmit={form.handleSubmit(submit)} noValidate className="flex min-h-0 flex-1 flex-col">
        <div className="flex min-h-0 flex-1 flex-col gap-6 overflow-y-auto p-5">
          <FieldGroup>
            <SwitchField name="enabled" label={t("enabled")} description={t("enabledDescription")} />
          </FieldGroup>
          {enabled && (
            <>
              <FieldGroup>
                <SelectField name="host_check.method" label={t("method")} options={methods} />
                {method !== "http" && (
                  <TextInputField
                    name="host_check.address"
                    label={t("address")}
                    description={t("addressDescription")}
                    placeholder="203.0.113.10"
                  />
                )}
                {method === "tcp" && (
                  <NumberField name="host_check.port" label={t("port")} description={t("portDescription")} min={1} max={65535} />
                )}
                {method === "http" && (
                  <>
                    <TextInputField
                      name="host_check.url"
                      type="url"
                      label={t("url")}
                      description={t("urlDescription")}
                      placeholder="https://example.com/"
                    />
                    <NumberField name="host_check.expected_status" label={t("expectedStatus")} min={100} max={599} />
                  </>
                )}
              </FieldGroup>
              <LocationsField agent={agent} agents={agents} />
            </>
          )}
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

// This server, then every other enrolled agent: an agent can't check its
// own host.
function LocationsField({ agent, agents }: { agent: Agent; agents: readonly Agent[] }) {
  const t = useTranslations("HostCheck");
  const errorText = useErrorText();
  const places = [
    { location: MASTER, label: t("thisServer") },
    ...agents
      .filter((a) => a.id !== agent.id && a.status !== "pending")
      .map((a) => ({ location: String(a.id), label: a.name })),
  ];

  return (
    <FieldSet>
      <FieldLegend>{t("locations")}</FieldLegend>
      <FieldDescription>{t("locationsDescription")}</FieldDescription>
      <Controller<Values, "host_check.locations">
        name="host_check.locations"
        render={({ field, fieldState }) => {
          const message = errorText(fieldState.error);
          const picked = new Set(field.value);
          return (
            <FieldGroup data-slot="checkbox-group" className="gap-3" data-invalid={fieldState.invalid || undefined}>
              {places.map((p, i) => {
                const id = `host-check-location-${p.location}`;
                return (
                  <Field key={p.location} orientation="horizontal">
                    <Checkbox
                      id={id}
                      ref={i === 0 ? field.ref : undefined}
                      checked={picked.has(p.location)}
                      aria-invalid={fieldState.invalid || undefined}
                      onCheckedChange={(on) =>
                        field.onChange(
                          on === true ? [...field.value, p.location] : field.value.filter((l) => l !== p.location),
                        )
                      }
                    />
                    <FieldLabel htmlFor={id} className="font-normal">
                      {p.label}
                    </FieldLabel>
                  </Field>
                );
              })}
              {message && <FieldError>{message}</FieldError>}
            </FieldGroup>
          );
        }}
      />
    </FieldSet>
  );
}
