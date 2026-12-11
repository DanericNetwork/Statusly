// Settings as the backend describes them (internal/settings.Info), and the
// conversion between them and form values. The setup wizard and the admin
// settings page use the same forms.

export type SettingValue = string | number | boolean;

export type SettingInfo = {
  key: string;
  // The environment variable that sets it, such as SITE_NAME.
  env: string;
  // A secret's value and default are masked, such as "sk_live_…a1b2".
  value: SettingValue;
  default: SettingValue;
  options?: SettingValue[];
  source: "env" | "db" | "default";
  // Set by .env: shown read-only with a "from .env" badge.
  locked: boolean;
  secret: boolean;
};

export type FormValues = Record<string, string | boolean>;

// The value a setting's input starts with. Secrets start empty: the mask is
// shown as a placeholder, and an empty field keeps the stored secret.
export function initialValue(info: SettingInfo, suggestion?: SettingValue): string | boolean {
  if (typeof info.value === "boolean") return info.value;
  if (info.secret) return "";
  const value = String(info.value);
  if (value === "" && suggestion !== undefined && !info.locked) return String(suggestion);
  return value;
}

export function initialValues(settings: SettingInfo[], suggestions: Record<string, SettingValue> = {}): FormValues {
  return Object.fromEntries(settings.map((info) => [info.key, initialValue(info, suggestions[info.key])]));
}

// The body of a settings save: {"key": value}, where null resets a setting
// to its default. Locked settings, untouched secrets and unchanged values are
// left out. An empty setting with no default is always sent, so the backend
// says when it is required.
export function settingsPayload(settings: SettingInfo[], values: FormValues): Record<string, SettingValue | null> {
  const out: Record<string, SettingValue | null> = {};
  for (const info of settings) {
    const value = values[info.key];
    if (info.locked || value === undefined) continue;
    if (typeof info.value === "boolean") {
      if (value !== info.value) out[info.key] = Boolean(value);
      continue;
    }
    const text = String(value);
    if (info.secret) {
      if (text !== "" && text !== info.value) out[info.key] = text;
      continue;
    }
    if (text === "" && info.default !== "") {
      if (info.source === "db") out[info.key] = null;
      continue;
    }
    if (text === String(info.value) && !(text === "" && info.source === "default")) continue;
    out[info.key] = typeof info.value === "number" ? Number(text) : text;
  }
  return out;
}

export type TestResult = { ok: true } | { ok: false; error: string };
