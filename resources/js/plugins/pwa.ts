import { ref } from "vue";
import { THEMES } from "../../theme";
import { syncPushSubscription } from "~/composables/usePushNotifications";
import { createPwaUpdater } from "~/utils/pwaUpdater";
import { readPushPublicKey } from "~/utils/pushSubscription";

type PwaUpdater = ReturnType<typeof createPwaUpdater>;

let updater: PwaUpdater | null = null;
const noUpdate = ref(false);

/*
 * The installable app (X5): registers the service worker in production builds (the dev server has no worker), keeps
 * the device's push subscription in step, and keeps the browser's title bar color on the app's theme.
 */
export function setupPwa(pageProps: unknown): void {
  syncThemeColor();
  if (!import.meta.env.PROD || !("serviceWorker" in navigator)) {
    return;
  }

  updater = createPwaUpdater({
    serviceWorker: navigator.serviceWorker,
    document,
    setInterval: (callback, ms) => window.setInterval(callback, ms),
    reload: () => window.location.reload(),
  });
  const start = () => {
    updater
      ?.start()
      .then(() => syncPushSubscription(readPushPublicKey(pageProps)))
      .catch((error: unknown) => console.error("Registering the service worker failed", error));
  };
  if (document.readyState === "complete") {
    start();
  } else {
    window.addEventListener("load", start, { once: true });
  }
}

// The update offer AppUpdatePrompt shows: false where there is no worker.
export function usePwaUpdate() {
  return {
    isUpdateAvailable: updater?.isUpdateAvailable ?? noUpdate,
    applyUpdate: () => (updater ? updater.applyUpdate() : window.location.reload()),
  };
}

// The installed app's title bar follows the page's theme, including after the theme toggle switches it.
function syncThemeColor(): void {
  const root = document.documentElement;
  let meta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]');
  if (!meta) {
    meta = document.createElement("meta");
    meta.name = "theme-color";
    document.head.append(meta);
  }
  const themeMeta = meta;
  const apply = () => {
    const theme = root.dataset.theme === "dark" ? "dark" : "light";
    themeMeta.content = String(THEMES[theme].colors?.surface ?? "");
  };
  apply();
  new MutationObserver(apply).observe(root, { attributes: true, attributeFilter: ["data-theme"] });
}
