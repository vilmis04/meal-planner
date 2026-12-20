import { usePage } from "@inertiajs/vue3";
import type { PushSupport } from "~/utils/pushSubscription";

const PUSH_SUBSCRIPTIONS_URL = "/api/push-subscriptions";

// "off" also covers a person who never decided; "denied" is a browser block only its site settings can lift.
export type PushState = "off" | "on" | "denied";

export type PushChangeResult = "done" | "denied" | "failed";

function detectPushSupport(): PushSupport {
  if (typeof window === "undefined") {
    return "unsupported";
  }
  return getPushSupport({
    hasServiceWorker: "serviceWorker" in navigator,
    hasPushManager: "PushManager" in window,
    hasNotification: "Notification" in window,
    isAppleMobile: isAppleMobileDevice(navigator.userAgent, navigator.maxTouchPoints),
    isStandalone: window.matchMedia("(display-mode: standalone)").matches,
  });
}

async function currentSubscription(): Promise<PushSubscription | null> {
  const registration = await navigator.serviceWorker.getRegistration();
  return (await registration?.pushManager.getSubscription()) ?? null;
}

async function saveSubscription(subscription: PushSubscription): Promise<void> {
  await $fetch(PUSH_SUBSCRIPTIONS_URL, { method: "POST", body: subscription.toJSON() });
}

// A subscription with the server's current key: the existing one, or a new one when there is none or it was made with
// keys that have since been rotated.
async function subscribeWithKey(registration: ServiceWorkerRegistration, publicKey: string): Promise<PushSubscription> {
  const existing = await registration.pushManager.getSubscription();
  if (existing && isSameServerKey(existing.options.applicationServerKey, publicKey)) {
    return existing;
  }
  await existing?.unsubscribe();
  return registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: decodeServerKey(publicKey) });
}

/*
 * Keeps this device's push subscription in step with the server at each start (X5): re-sends it (the server may have
 * dropped it), and subscribes again with the new key after the VAPID keys were rotated. Nothing happens for a device
 * that never turned push on, or while push is off on the server.
 */
export async function syncPushSubscription(publicKey: string | null): Promise<void> {
  if (!publicKey || detectPushSupport() !== "supported" || Notification.permission !== "granted") {
    return;
  }
  try {
    const registration = await navigator.serviceWorker.getRegistration();
    if (!registration || !(await registration.pushManager.getSubscription())) {
      return;
    }
    await saveSubscription(await subscribeWithKey(registration, publicKey));
  } catch (error) {
    console.error("Keeping the push subscription up to date failed", error);
  }
}

// Push notifications on this device (X5): only offered while the server has push on (features.push).
export function usePushNotifications() {
  const page = usePage();
  const publicKey = computed(() => readPushPublicKey(page.props));
  const support = detectPushSupport();
  const state = useState<PushState>("push-state", () => "off");
  const isBusy = ref(false);

  const isAvailable = computed(() => publicKey.value !== null && support !== "unsupported");

  const refresh = async (): Promise<void> => {
    if (support !== "supported" || !publicKey.value) {
      return;
    }
    if (Notification.permission === "denied") {
      state.value = "denied";
      return;
    }
    const subscription = await currentSubscription().catch(() => null);
    state.value = subscription && Notification.permission === "granted" ? "on" : "off";
  };

  // Asks the browser's permission (from the person's tap, as iOS requires), subscribes and saves this device.
  const enable = async (): Promise<PushChangeResult> => {
    const key = publicKey.value;
    if (!key || support !== "supported") {
      return "failed";
    }
    isBusy.value = true;
    try {
      const permission = await Notification.requestPermission();
      if (permission !== "granted") {
        state.value = permission === "denied" ? "denied" : "off";
        return "denied";
      }
      const registration = await navigator.serviceWorker.getRegistration();
      if (!registration) {
        return "failed";
      }
      await saveSubscription(await subscribeWithKey(registration, key));
      state.value = "on";
      return "done";
    } catch (error) {
      console.error("Turning on push notifications failed", error);
      return "failed";
    } finally {
      isBusy.value = false;
    }
  };

  // Forgets this device on the server and in the browser. Should the server call fail, the browser still unsubscribes:
  // the push service then refuses the next push and the server drops the device itself.
  const disable = async (): Promise<PushChangeResult> => {
    isBusy.value = true;
    try {
      const subscription = await currentSubscription();
      if (subscription) {
        await $fetch(PUSH_SUBSCRIPTIONS_URL, {
          method: "DELETE",
          body: { endpoint: subscription.endpoint },
          ignoreResponseError: true,
        }).catch(() => undefined);
        await subscription.unsubscribe();
      }
      state.value = "off";
      return "done";
    } catch (error) {
      console.error("Turning off push notifications failed", error);
      return "failed";
    } finally {
      isBusy.value = false;
    }
  };

  return { support, isAvailable, state: readonly(state), isBusy: readonly(isBusy), refresh, enable, disable };
}
