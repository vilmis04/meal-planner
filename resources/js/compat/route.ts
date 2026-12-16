/*
 * The router API the pages were written against (Nuxt's useRoute, useRouter and navigateTo), over Inertia: the server
 * owns the routes, and every navigation is an Inertia visit. Keeping the API let the pages move over unchanged.
 */
import { router, usePage } from "@inertiajs/vue3";
import { computed, reactive } from "vue";

export type LocationQueryValue = string | null;
export type LocationQuery = Record<string, LocationQueryValue | LocationQueryValue[]>;
export type RouteQueryInput = Record<string, string | number | null | undefined | (string | number | null)[]>;
export type RouteLocationRaw = string | { path?: string; query?: RouteQueryInput; hash?: string };

export interface CurrentRoute {
  readonly path: string;
  readonly fullPath: string;
  readonly hash: string;
  readonly query: LocationQuery;
  readonly params: Readonly<Record<string, string>>;
}

interface NavigateOptions {
  replace?: boolean;
  external?: boolean;
}

const ORIGIN_PLACEHOLDER = "http://placeholder.invalid";

export function useRoute(): CurrentRoute {
  const page = usePage();
  const url = computed(() => new URL(page.url, ORIGIN_PLACEHOLDER));

  return reactive({
    path: computed(() => url.value.pathname),
    fullPath: computed(() => `${url.value.pathname}${url.value.search}${url.value.hash}`),
    hash: computed(() => url.value.hash),
    query: computed(() => parseQuery(url.value.searchParams)),
    params: computed(() => readRouteParams(page.props.routeParams)),
  });
}

export function useRouter() {
  return {
    push: (to: RouteLocationRaw) => navigateTo(to),
    replace: (to: RouteLocationRaw) => navigateTo(to, { replace: true }),
    back: () => window.history.back(),
  };
}

export function navigateTo(to: RouteLocationRaw, { replace = false, external = false }: NavigateOptions = {}): Promise<void> {
  const href = resolveHref(to);
  if (external) {
    window.location.assign(href);
    return Promise.resolve();
  }

  const currentPath = window.location.pathname;
  const targetPath = new URL(href, window.location.origin).pathname;

  return new Promise((resolve) => {
    router.visit(href, {
      replace,
      // Only the query changed (a filter, a tab): the page stays mounted with its state, as a Nuxt page did.
      preserveState: targetPath === currentPath,
      preserveScroll: targetPath === currentPath,
      onFinish: () => resolve(),
    });
  });
}

export function resolveHref(to: RouteLocationRaw): string {
  if (typeof to === "string") {
    return to;
  }

  const path = to.path ?? window.location.pathname;
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(to.query ?? {})) {
    for (const item of Array.isArray(value) ? value : [value]) {
      if (item !== null && item !== undefined) {
        search.append(key, String(item));
      }
    }
  }
  const queryString = search.toString();

  return `${path}${queryString ? `?${queryString}` : ""}${to.hash ?? ""}`;
}

function parseQuery(searchParams: URLSearchParams): LocationQuery {
  const query: LocationQuery = {};
  for (const key of new Set(searchParams.keys())) {
    const values = searchParams.getAll(key);
    query[key] = values.length === 1 ? (values[0] ?? null) : values;
  }

  return query;
}

function readRouteParams(value: unknown): Record<string, string> {
  if (typeof value !== "object" || value === null) {
    return {};
  }

  return Object.fromEntries(Object.entries(value).filter((entry): entry is [string, string] => typeof entry[1] === "string"));
}
