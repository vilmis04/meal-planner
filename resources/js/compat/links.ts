/*
 * Links over Inertia visits, standing in for Nuxt's NuxtLink and NuxtPage and for vue-router's RouterLink, so the
 * templates and Vuetify's `to` props kept working.
 */
import { usePage } from "@inertiajs/vue3";
import { computed, defineComponent, h, inject, Suspense, toValue } from "vue";
import type { Component, InjectionKey, MaybeRefOrGetter, PropType } from "vue";
import { navigateTo, resolveHref } from "./route";
import type { RouteLocationRaw } from "./route";

interface LinkState {
  href: string;
  path: string;
  query: Record<string, string>;
  isActive: boolean;
  isExactActive: boolean;
}

interface UseLinkOptions {
  to: MaybeRefOrGetter<RouteLocationRaw>;
  replace?: MaybeRefOrGetter<boolean | undefined>;
}

const ORIGIN_PLACEHOLDER = "http://placeholder.invalid";

// The child page a parent page (pages/recipes.vue) shows where it places <NuxtPage />.
export const CHILD_PAGE_KEY: InjectionKey<Component | null> = Symbol("child-page");

export function useLink({ to, replace }: UseLinkOptions) {
  const page = usePage();
  const state = computed<LinkState>(() => {
    const href = resolveHref(toValue(to));
    const target = new URL(href, ORIGIN_PLACEHOLDER);
    const currentPath = new URL(page.url, ORIGIN_PLACEHOLDER).pathname;

    return {
      href,
      path: target.pathname,
      query: Object.fromEntries(target.searchParams),
      isExactActive: currentPath === target.pathname,
      // As vue-router's: the link's page or a page below it ("/recipes" while "/recipes/1" is open).
      isActive: currentPath === target.pathname || (target.pathname !== "/" && currentPath.startsWith(`${target.pathname}/`)),
    };
  });

  const navigate = (event?: MouseEvent): Promise<void> | undefined => {
    if (event && isOpeningElsewhere(event)) {
      return undefined;
    }
    event?.preventDefault();
    return navigateTo(state.value.href, { replace: toValue(replace) ?? false });
  };

  return {
    route: computed(() => ({ href: state.value.href, path: state.value.path, query: state.value.query })),
    href: computed(() => state.value.href),
    isActive: computed(() => state.value.isActive),
    isExactActive: computed(() => state.value.isExactActive),
    navigate,
  };
}

export const NuxtLink = defineComponent({
  name: "NuxtLink",
  props: {
    to: { type: [String, Object] as PropType<RouteLocationRaw>, required: true },
    replace: { type: Boolean, default: false },
    activeClass: { type: String, default: undefined },
  },
  setup(props, { slots }) {
    const link = useLink({ to: () => props.to, replace: () => props.replace });

    return () =>
      h(
        "a",
        { href: link.href.value, class: link.isActive.value ? props.activeClass : undefined, onClick: link.navigate },
        slots.default?.(),
      );
  },
});

// Vuetify's `to` props look for a global RouterLink with a static useLink, as vue-router's has.
export const RouterLink = Object.assign(
  defineComponent({ name: "RouterLink", extends: NuxtLink }),
  { useLink },
);

export const NuxtPage = defineComponent({
  name: "NuxtPage",
  setup() {
    const childPage = inject(CHILD_PAGE_KEY, null);
    const page = usePage();

    // A new child for each path (another recipe), the same one when only the query changes (the meal filter).
    const childKey = computed(() => new URL(page.url, ORIGIN_PLACEHOLDER).pathname);

    return () => (childPage ? h(Suspense, null, { default: () => h(childPage, { key: childKey.value }) }) : null);
  },
});

// Ctrl- or middle-click and the like open the link elsewhere; the browser handles those itself.
function isOpeningElsewhere(event: MouseEvent): boolean {
  return event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey;
}
