import { describe, expect, it } from "vitest";
import { decodeServerKey, getPushSupport, isAppleMobileDevice, isSameServerKey, readPushPublicKey } from "./pushSubscription";

const FULL = { hasServiceWorker: true, hasPushManager: true, hasNotification: true, isAppleMobile: false, isStandalone: false };

describe("getPushSupport", () => {
  it("is supported where the browser has a worker, push and notifications", () => {
    expect(getPushSupport(FULL)).toBe("supported");
    expect(getPushSupport({ ...FULL, hasPushManager: false })).toBe("unsupported");
    expect(getPushSupport({ ...FULL, hasNotification: false })).toBe("unsupported");
  });

  it("asks iPhone and iPad users to add the app to the Home Screen first", () => {
    expect(getPushSupport({ ...FULL, isAppleMobile: true, hasPushManager: false })).toBe("needs-install");
    expect(getPushSupport({ ...FULL, isAppleMobile: true, isStandalone: true })).toBe("supported");
  });
});

describe("isAppleMobileDevice", () => {
  it("recognises iPhones and iPads, including iPadOS posing as a Mac", () => {
    expect(isAppleMobileDevice("Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X)", 5)).toBe(true);
    expect(isAppleMobileDevice("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)", 5)).toBe(true);
    expect(isAppleMobileDevice("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)", 0)).toBe(false);
    expect(isAppleMobileDevice("Mozilla/5.0 (Linux; Android 14; Pixel 8)", 5)).toBe(false);
  });
});

describe("server keys", () => {
  const key = "BAECAwQ-_w";

  it("decodes URL-safe base64 without padding", () => {
    expect(Array.from(decodeServerKey(key))).toEqual([4, 1, 2, 3, 4, 62, 255]);
  });

  it("tells whether a subscription was made with the current key", () => {
    expect(isSameServerKey(new Uint8Array([4, 1, 2, 3, 4, 62, 255]).buffer, key)).toBe(true);
    expect(isSameServerKey(new Uint8Array([4, 1, 2, 3, 4, 62, 254]).buffer, key)).toBe(false);
    expect(isSameServerKey(new Uint8Array([4, 1]).buffer, key)).toBe(false);
    expect(isSameServerKey(null, key)).toBe(false);
  });
});

describe("readPushPublicKey", () => {
  it("is the shared key only while push is on", () => {
    expect(readPushPublicKey({ features: { push: true }, push: { publicKey: "BKey" } })).toBe("BKey");
    expect(readPushPublicKey({ features: { push: false }, push: { publicKey: "" } })).toBeNull();
    expect(readPushPublicKey({ features: { push: true }, push: { publicKey: "" } })).toBeNull();
    expect(readPushPublicKey({})).toBeNull();
  });
});
