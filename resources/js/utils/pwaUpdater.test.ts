import { describe, expect, it, vi } from "vitest";
import { createPwaUpdater, PWA_UPDATE_CHECK_INTERVAL_MS, SERVICE_WORKER_URL, SKIP_WAITING_MESSAGE } from "./pwaUpdater";
import type { PwaUpdaterEnvironment } from "./pwaUpdater";

type Listener = () => void;

class FakeTarget {
  listeners = new Map<string, Listener[]>();
  addEventListener(type: string, listener: Listener) {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), listener]);
  }
  emit(type: string) {
    this.listeners.get(type)?.forEach((listener) => listener());
  }
}

class FakeWorker extends FakeTarget {
  state = "installing";
  postMessage = vi.fn();
}

class FakeRegistration extends FakeTarget {
  waiting: FakeWorker | null = null;
  installing: FakeWorker | null = null;
  update = vi.fn(async () => undefined);
}

function setUp({ hasController = true, waiting = false } = {}) {
  const registration = new FakeRegistration();
  if (waiting) {
    registration.waiting = new FakeWorker();
  }
  const container = Object.assign(new FakeTarget(), {
    controller: hasController ? {} : null,
    register: vi.fn(async () => registration),
  });
  const documentTarget = Object.assign(new FakeTarget(), { visibilityState: "visible" });
  let tick: Listener = () => undefined;
  const environment = {
    serviceWorker: container,
    document: documentTarget,
    setInterval: vi.fn((callback: Listener) => {
      tick = callback;
    }),
    reload: vi.fn(),
  };
  const updater = createPwaUpdater(environment as unknown as PwaUpdaterEnvironment);

  return { updater, registration, container, documentTarget, environment, tick: () => tick() };
}

describe("createPwaUpdater", () => {
  it("registers the worker for the whole site, bypassing the HTTP cache", async () => {
    const { updater, container, environment } = setUp();
    await updater.start();

    expect(container.register).toHaveBeenCalledWith(SERVICE_WORKER_URL, { scope: "/", updateViaCache: "none" });
    expect(environment.setInterval).toHaveBeenCalledWith(expect.any(Function), PWA_UPDATE_CHECK_INTERVAL_MS);
  });

  it("checks for a new version every hour and whenever the app comes back to the foreground", async () => {
    const { updater, registration, documentTarget, tick } = setUp();
    await updater.start();

    tick();
    documentTarget.emit("visibilitychange");
    documentTarget.visibilityState = "hidden";
    documentTarget.emit("visibilitychange");

    expect(registration.update).toHaveBeenCalledTimes(2);
  });

  it("survives a failed check while offline", async () => {
    const { updater, registration } = setUp();
    await updater.start();
    registration.update.mockRejectedValueOnce(new Error("offline"));

    await expect(updater.checkForUpdate()).resolves.toBeUndefined();
  });

  it("offers the update when a new worker finishes installing", async () => {
    const { updater, registration } = setUp();
    await updater.start();
    expect(updater.isUpdateAvailable.value).toBe(false);

    const worker = new FakeWorker();
    registration.installing = worker;
    registration.emit("updatefound");
    worker.state = "installed";
    worker.emit("statechange");

    expect(updater.isUpdateAvailable.value).toBe(true);
  });

  it("offers an update that was already waiting when the page opened", async () => {
    const { updater } = setUp({ waiting: true });
    await updater.start();

    expect(updater.isUpdateAvailable.value).toBe(true);
  });

  it("does not offer anything on the first install", async () => {
    const { updater, registration } = setUp({ hasController: false });
    await updater.start();
    const worker = new FakeWorker();
    registration.installing = worker;
    registration.emit("updatefound");
    worker.state = "installed";
    worker.emit("statechange");

    expect(updater.isUpdateAvailable.value).toBe(false);
  });

  it("activates the waiting worker and reloads once when it takes over", async () => {
    const { updater, registration, container, environment } = setUp({ waiting: true });
    await updater.start();

    updater.applyUpdate();
    expect(registration.waiting?.postMessage).toHaveBeenCalledWith(SKIP_WAITING_MESSAGE);

    container.emit("controllerchange");
    container.emit("controllerchange");
    expect(environment.reload).toHaveBeenCalledTimes(1);
  });

  it("does not reload when the first worker takes over a fresh install", async () => {
    const { updater, container, environment } = setUp({ hasController: false });
    await updater.start();

    container.emit("controllerchange");
    expect(environment.reload).not.toHaveBeenCalled();
  });

  it("just reloads when asked to update with nothing waiting", async () => {
    const { updater, environment } = setUp();
    await updater.start();

    updater.applyUpdate();
    expect(environment.reload).toHaveBeenCalledTimes(1);
  });
});
