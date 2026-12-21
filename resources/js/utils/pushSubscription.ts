import { z } from "zod";

// Whether this browser can get push notifications (X5): "needs-install" is an iPhone or iPad in Safari, which only
// delivers them to the app once it is added to the Home Screen.
export type PushSupport = "supported" | "needs-install" | "unsupported";

export interface PushSupportEnvironment {
  hasServiceWorker: boolean;
  hasPushManager: boolean;
  hasNotification: boolean;
  isAppleMobile: boolean;
  isStandalone: boolean;
}

export function getPushSupport(environment: PushSupportEnvironment): PushSupport {
  if (environment.isAppleMobile && !environment.isStandalone) {
    return "needs-install";
  }
  if (environment.hasServiceWorker && environment.hasPushManager && environment.hasNotification) {
    return "supported";
  }
  return "unsupported";
}

// iPadOS reports itself as a Mac; a Mac has no touch screen.
export function isAppleMobileDevice(userAgent: string, maxTouchPoints: number): boolean {
  return /iPhone|iPad|iPod/.test(userAgent) || (/Macintosh/.test(userAgent) && maxTouchPoints > 1);
}

// The VAPID public key as the server shares it (URL-safe base64) in the bytes PushManager.subscribe takes.
export function decodeServerKey(key: string): Uint8Array<ArrayBuffer> {
  const base64 = (key + "=".repeat((4 - (key.length % 4)) % 4)).replace(/-/g, "+").replace(/_/g, "/");
  const raw = atob(base64);
  const bytes = new Uint8Array(new ArrayBuffer(raw.length));
  for (let index = 0; index < raw.length; index++) {
    bytes[index] = raw.charCodeAt(index);
  }
  return bytes;
}

// Whether a saved subscription was made with the server's current key; after the keys are rotated it was not, and the
// push service refuses it, so the device subscribes again.
export function isSameServerKey(subscriptionKey: ArrayBuffer | null | undefined, key: string): boolean {
  if (!subscriptionKey) {
    return false;
  }
  const current = decodeServerKey(key);
  const saved = new Uint8Array(subscriptionKey);
  return saved.length === current.length && saved.every((byte, index) => byte === current[index]);
}

// What the server shares about push: whether it is on and the key to subscribe with (bootstrap/app.go).
const sharedPushSchema = z.object({
  features: z.object({ push: z.boolean() }),
  push: z.object({ publicKey: z.string() }),
});

export function readPushPublicKey(pageProps: unknown): string | null {
  const shared = sharedPushSchema.safeParse(pageProps).data;
  return shared?.features.push && shared.push.publicKey ? shared.push.publicKey : null;
}
