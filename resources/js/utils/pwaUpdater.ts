import { readonly, ref } from "vue";

// How often an open app asks whether a new version was deployed, on top of asking at start and whenever it comes back
// to the foreground (X5).
export const PWA_UPDATE_CHECK_INTERVAL_MS = 60 * 60 * 1000;

export const SERVICE_WORKER_URL = "/sw.js";

export const SKIP_WAITING_MESSAGE = { type: "SKIP_WAITING" } as const;

// The parts of the browser the updater uses, so tests can stand in for them.
export interface PwaUpdaterEnvironment {
  serviceWorker: Pick<ServiceWorkerContainer, "register" | "addEventListener" | "controller">;
  document: Pick<Document, "addEventListener" | "visibilityState">;
  setInterval: (callback: () => void, ms: number) => unknown;
  reload: () => void;
}

/*
 * Registers the service worker and keeps an installed app on the latest deploy (X5): it checks for a new worker at
 * start, when the app becomes visible again and every hour. A new worker waits; `isUpdateAvailable` turns true so the
 * page can offer "Reload", and `applyUpdate` activates it, after which every open window reloads once into the new
 * version. The first worker of a fresh install takes over without a reload.
 */
export function createPwaUpdater(environment: PwaUpdaterEnvironment) {
  const isUpdateAvailable = ref(false);
  let registration: ServiceWorkerRegistration | null = null;
  let isReloading = false;

  const checkForUpdate = async (): Promise<void> => {
    try {
      await registration?.update();
    } catch {
      // Offline, or the server is restarting: the next check tries again.
    }
  };

  const watchInstalling = (worker: ServiceWorker | null): void => {
    worker?.addEventListener("statechange", () => {
      if (worker.state === "installed" && environment.serviceWorker.controller) {
        isUpdateAvailable.value = true;
      }
    });
  };

  const start = async (): Promise<void> => {
    // Only a page that already ran under a worker reloads when another takes over; a first install just carries on.
    const hadController = environment.serviceWorker.controller !== null;
    environment.serviceWorker.addEventListener("controllerchange", () => {
      if (!hadController || isReloading) {
        return;
      }
      isReloading = true;
      environment.reload();
    });

    registration = await environment.serviceWorker.register(SERVICE_WORKER_URL, { scope: "/", updateViaCache: "none" });
    if (registration.waiting && environment.serviceWorker.controller) {
      isUpdateAvailable.value = true;
    }
    watchInstalling(registration.installing);
    registration.addEventListener("updatefound", () => watchInstalling(registration?.installing ?? null));

    environment.document.addEventListener("visibilitychange", () => {
      if (environment.document.visibilityState === "visible") {
        void checkForUpdate();
      }
    });
    environment.setInterval(() => void checkForUpdate(), PWA_UPDATE_CHECK_INTERVAL_MS);
  };

  const applyUpdate = (): void => {
    const waiting = registration?.waiting;
    if (!waiting) {
      environment.reload();
      return;
    }
    waiting.postMessage(SKIP_WAITING_MESSAGE);
  };

  return { isUpdateAvailable: readonly(isUpdateAvailable), start, checkForUpdate, applyUpdate };
}
