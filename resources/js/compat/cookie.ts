interface CookieOptions {
  maxAgeSeconds?: number;
}

export function readCookie(name: string): string | null {
  const prefix = `${encodeURIComponent(name)}=`;
  const entry = document.cookie.split("; ").find((cookie) => cookie.startsWith(prefix));

  return entry === undefined ? null : decodeURIComponent(entry.slice(prefix.length));
}

// Without maxAgeSeconds the cookie lasts for the browser session.
export function writeCookie(name: string, value: string, { maxAgeSeconds }: CookieOptions = {}): void {
  const maxAge = maxAgeSeconds === undefined ? "" : `; max-age=${maxAgeSeconds}`;
  document.cookie = `${encodeURIComponent(name)}=${encodeURIComponent(value)}; path=/; samesite=lax${maxAge}`;
}

export function deleteCookie(name: string): void {
  document.cookie = `${encodeURIComponent(name)}=; path=/; samesite=lax; max-age=0`;
}
