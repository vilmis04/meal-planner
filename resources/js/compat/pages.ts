/*
 * Resolves the page component the server names (its path under resources/js/pages, as Nuxt named its routes) and puts
 * it in its layout, as Nuxt's file-based routing did.
 */
import { defineComponent, h, provide, Suspense } from "vue";
import type { Component, DefineComponent } from "vue";
import DefaultLayout from "~/layouts/default.vue";
import { CHILD_PAGE_KEY } from "./links";

export type PageModule = { default: DefineComponent };
type PageLoaders = Record<string, () => Promise<PageModule>>;

const PAGE_PATH_PREFIX = "./pages/";

// Pages wait for their data with top-level await, which needs a <Suspense> above them, as NuxtPage had.
const SuspenseBoundary = defineComponent({
  name: "PageSuspense",
  setup: (_, { slots }) => () => h(Suspense, null, { default: () => slots.default?.() }),
});

const parentPages = new Map<string, DefineComponent>();
const pagesInLayout = new WeakSet<DefineComponent>();

export function createPageResolver(loaders: PageLoaders) {
  return async (name: string): Promise<DefineComponent> => {
    const page = await loadPage(loaders, name);
    const parentName = findParentPageName(loaders, name);
    const resolved = parentName ? await wrapInParent(loaders, parentName, name, page) : page;

    // Page modules are cached, so each is put in its layout only once.
    if (!pagesInLayout.has(resolved)) {
      resolved.layout = [resolved.layout ?? DefaultLayout, SuspenseBoundary];
      // Inertia passes every shared prop (auth, features, ...) to the page; those a page does not declare must not
      // land on its root element as HTML attributes.
      resolved.inheritAttrs = false;
      pagesInLayout.add(resolved);
    }
    return resolved;
  };
}

async function loadPage(loaders: PageLoaders, name: string): Promise<DefineComponent> {
  const load = loaders[`${PAGE_PATH_PREFIX}${name}.vue`];
  if (!load) {
    throw new Error(`Unknown page: ${name}`);
  }
  return (await load()).default;
}

// "recipes/[id]" shows inside pages/recipes.vue, which places it with <NuxtPage />.
function findParentPageName(loaders: PageLoaders, name: string): string | null {
  const slashIndex = name.indexOf("/");
  if (slashIndex === -1) {
    return null;
  }
  const parentName = name.slice(0, slashIndex);
  return `${PAGE_PATH_PREFIX}${parentName}.vue` in loaders ? parentName : null;
}

// One wrapper per child page. Opening another page remounts it, the parent included; the parent's data is kept in
// shared state (useState), so it is not loaded again.
async function wrapInParent(
  loaders: PageLoaders,
  parentName: string,
  childName: string,
  child: Component,
): Promise<DefineComponent> {
  const cached = parentPages.get(childName);
  if (cached) {
    return cached;
  }

  const parent = await loadPage(loaders, parentName);
  const wrapper = defineComponent({
    name: `${parent.name ?? parentName}WithChild`,
    setup() {
      provide(CHILD_PAGE_KEY, child);
      return () => h(parent);
    },
  }) as DefineComponent;
  wrapper.layout = parent.layout;
  parentPages.set(childName, wrapper);

  return wrapper;
}
