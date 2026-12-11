import { describe, expect, it } from "vitest";

import { initialValues, settingsPayload, type SettingInfo } from "./settings";

function info(key: string, over: Partial<SettingInfo> = {}): SettingInfo {
  return { key, env: key.toUpperCase(), value: "", default: "", source: "default", locked: false, secret: false, ...over };
}

describe("initialValues", () => {
  it("uses a suggestion only for an empty, unlocked setting", () => {
    const settings = [info("public_url"), info("site_name", { value: "Statusly", default: "Statusly" })];
    expect(initialValues(settings, { public_url: "http://localhost", site_name: "x" })).toEqual({
      public_url: "http://localhost",
      site_name: "Statusly",
    });
  });

  it("starts secrets empty", () => {
    expect(initialValues([info("smtp_password", { secret: true, value: "hunter…ab12" })])).toEqual({ smtp_password: "" });
  });
});

describe("settingsPayload", () => {
  const settings = [
    info("site_name", { value: "Statusly", default: "Statusly" }),
    info("public_url"),
    info("noindex", { value: false, default: false }),
    info("signup_open", { value: true, default: false, source: "env", locked: true }),
    info("time_zone", { value: "Europe/Berlin", default: "Europe/Amsterdam", source: "db" }),
    info("smtp_password", { secret: true, value: "abc…1234" }),
  ];
  const start = initialValues(settings);

  it("sends empty settings that have no default, so the backend can say they're needed", () => {
    expect(settingsPayload(settings, start)).toEqual({ public_url: "" });
  });

  it("sends changes, resets emptied settings and leaves out locked ones and kept secrets", () => {
    const payload = settingsPayload(settings, {
      ...start,
      site_name: "Acme status",
      public_url: "https://status.acme.test",
      noindex: true,
      signup_open: false,
      time_zone: "",
    });
    expect(payload).toEqual({
      site_name: "Acme status",
      public_url: "https://status.acme.test",
      noindex: true,
      time_zone: null,
    });
  });

  it("sends a new secret, but not the mask", () => {
    expect(settingsPayload(settings, { ...start, smtp_password: "abc…1234" })).not.toHaveProperty("smtp_password");
    expect(settingsPayload(settings, { ...start, smtp_password: "new-secret" })).toMatchObject({ smtp_password: "new-secret" });
  });
});
