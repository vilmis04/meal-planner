/*
 * Nuxt's $fetch, for the app's own JSON endpoints: JSON in and out, the CSRF token from the XSRF-TOKEN cookie the
 * server sets on every page, and an error thrown on a failed status unless ignoreResponseError is set.
 */
import { readCookie } from "./cookie";

const XSRF_COOKIE = "XSRF-TOKEN";

interface FetchOptions {
  method?: "GET" | "POST" | "PUT" | "PATCH" | "DELETE";
  body?: unknown;
  ignoreResponseError?: boolean;
  // Accepted for the call sites' sake: nothing is ever retried.
  retry?: 0;
}

export interface FetchResponse<T> {
  status: number;
  _data: T | undefined;
}

export class FetchError extends Error {
  constructor(
    readonly status: number,
    readonly data: unknown,
  ) {
    super(`Request failed with status ${status}`);
    this.name = "FetchError";
  }
}

async function fetchRaw<T = unknown>(url: string, options: FetchOptions = {}): Promise<FetchResponse<T>> {
  const response = await sendJsonRequest(url, options);
  const data = (await readJson(response)) as T | undefined;
  if (!response.ok && !options.ignoreResponseError) {
    throw new FetchError(response.status, data);
  }

  return { status: response.status, _data: data };
}

async function fetchData<T = unknown>(url: string, options: FetchOptions = {}): Promise<T | undefined> {
  return (await fetchRaw<T>(url, options))._data;
}

export const $fetch = Object.assign(fetchData, { raw: fetchRaw });

export function sendJsonRequest(url: string, { method = "GET", body }: FetchOptions = {}): Promise<Response> {
  const headers: Record<string, string> = { Accept: "application/json", "X-Requested-With": "XMLHttpRequest" };
  const xsrfToken = readCookie(XSRF_COOKIE);
  if (xsrfToken) {
    headers["X-XSRF-TOKEN"] = xsrfToken;
  }
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
  }

  return fetch(url, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
    credentials: "same-origin",
  });
}

async function readJson(response: Response): Promise<unknown> {
  const text = await response.text();
  if (!text) {
    return undefined;
  }
  try {
    return JSON.parse(text);
  } catch {
    return undefined;
  }
}
