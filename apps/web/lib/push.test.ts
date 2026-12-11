import { describe, expect, it } from "vitest";

import { base64UrlToBytes, deviceName } from "./push";

describe("base64UrlToBytes", () => {
  it("decodes base64url without padding, as the VAPID key comes", () => {
    expect(base64UrlToBytes("-_8")).toEqual(Uint8Array.from([0xfb, 0xff]));
    const key = Uint8Array.from({ length: 65 }, (_, i) => (i * 7) % 256);
    expect(base64UrlToBytes(Buffer.from(key).toString("base64url"))).toEqual(key);
  });
});

describe("deviceName", () => {
  it.each([
    ["Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Chrome", "macOS"],
    ["Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0", "Edge", "Windows"],
    ["Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36", "Chrome", "Android"],
    ["Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", "Firefox", "Linux"],
    // An app on the Home Screen leaves "Safari" out.
    ["Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148", "Safari", "iOS"],
  ])("reads %s", (userAgent, browser, os) => {
    expect(deviceName(userAgent)).toEqual({ browser, os });
  });

  it("gives up on a user agent it doesn't know", () => {
    expect(deviceName("curl/8.7.1")).toBeNull();
    expect(deviceName("")).toBeNull();
  });
});
