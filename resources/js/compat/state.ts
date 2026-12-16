/*
 * The state and data loading API the composables and pages were written against (Nuxt's useState, callOnce and
 * useAsyncData), for a single-page app with no server render: state lives for the browser tab.
 */
import { router } from "@inertiajs/vue3";
import { getCurrentInstance, onUnmounted, ref, shallowRef, watch } from "vue";
import type { Ref, ShallowRef, WatchSource } from "vue";

type AsyncDataStatus = "idle" | "pending" | "success" | "error";

export interface AsyncData<T> {
  data: ShallowRef<T | undefined>;
  pending: Ref<boolean>;
  error: ShallowRef<unknown>;
  status: Ref<AsyncDataStatus>;
  refresh: () => Promise<void>;
}

interface AsyncDataOptions {
  watch?: WatchSource[];
}

interface AsyncDataEntry<T> extends AsyncData<T> {
  userCount: number;
  request: Promise<void> | null;
}

interface CallOnceOptions {
  mode?: "navigation";
}

const stateByKey = new Map<string, Ref<unknown>>();
const asyncDataByKey = new Map<string, AsyncDataEntry<unknown>>();
const callOnceRuns = new Map<string, { navigation: number; run: Promise<void> }>();
let navigation = 0;

// Every visit starts a navigation, so callOnce(..., { mode: "navigation" }) runs again on the next page.
router.on("start", () => {
  navigation++;
});

export function useState<T>(key: string, init?: () => T): Ref<T> {
  let state = stateByKey.get(key);
  if (!state) {
    state = ref(init?.());
    stateByKey.set(key, state);
  }

  return state as Ref<T>;
}

// Runs fn once per key on each navigation, however many components ask for it then.
export function callOnce(key: string, fn: () => unknown, _options?: CallOnceOptions): Promise<void> {
  const previous = callOnceRuns.get(key);
  if (previous?.navigation === navigation) {
    return previous.run;
  }

  const run = Promise.resolve(fn()).then(() => undefined);
  callOnceRuns.set(key, { navigation, run });

  return run;
}

// Loads data when the first component using the key mounts, and shares it with every other component using the same
// key meanwhile. Awaiting the result waits for the load, so a page can render with its data.
export function useAsyncData<T>(
  key: string,
  fn: () => Promise<T>,
  options: AsyncDataOptions = {},
): Promise<AsyncData<T>> & AsyncData<T> {
  let entry = asyncDataByKey.get(key) as AsyncDataEntry<T> | undefined;
  if (!entry) {
    entry = createEntry(fn);
    asyncDataByKey.set(key, entry as AsyncDataEntry<unknown>);
  }
  const shared = entry;

  if (shared.userCount === 0 && !shared.request) {
    void shared.refresh();
  }
  shared.userCount++;

  if (getCurrentInstance()) {
    onUnmounted(() => {
      shared.userCount--;
      if (shared.userCount === 0) {
        asyncDataByKey.delete(key);
      }
    });
  }

  if (options.watch?.length) {
    watch(options.watch, () => shared.refresh());
  }

  const result: AsyncData<T> = {
    data: shared.data,
    pending: shared.pending,
    error: shared.error,
    status: shared.status,
    refresh: shared.refresh,
  };

  return Object.assign((shared.request ?? Promise.resolve()).then(() => result), result);
}

function createEntry<T>(fn: () => Promise<T>): AsyncDataEntry<T> {
  const entry: AsyncDataEntry<T> = {
    data: shallowRef<T | undefined>(undefined),
    pending: ref(false),
    error: shallowRef<unknown>(null),
    status: ref<AsyncDataStatus>("idle"),
    userCount: 0,
    request: null,
    refresh: () => {
      entry.pending.value = true;
      entry.status.value = "pending";
      const request: Promise<void> = fn()
        .then(
          (value) => {
            // An answer to an older refresh (the range changed meanwhile) must not replace the newer one.
            if (entry.request !== request) {
              return;
            }
            entry.data.value = value;
            entry.error.value = null;
            entry.status.value = "success";
          },
          (error: unknown) => {
            if (entry.request !== request) {
              return;
            }
            console.error("Loading data failed", error);
            entry.error.value = error;
            entry.status.value = "error";
          },
        )
        .finally(() => {
          // A newer refresh owns the entry now; only the last one ends the pending state.
          if (entry.request === request) {
            entry.request = null;
            entry.pending.value = false;
          }
        });
      entry.request = request;

      return request;
    },
  };

  return entry;
}
