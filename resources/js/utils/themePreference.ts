import { z } from "zod";
import { readCookie, writeCookie } from "~/compat/cookie";
import type { ThemePreference } from "~/types/profile.types";
import { THEME_PREFERENCES } from "~/utils/profile";

// The server reads the same cookie to paint the first frame in the right theme (appearance.ThemePreference).
const THEME_COOKIE = "theme";
const THEME_COOKIE_MAX_AGE_SECONDS = 60 * 60 * 24 * 365;
const themePreferenceSchema = z.enum(THEME_PREFERENCES);

export function readThemePreference(): ThemePreference {
  return themePreferenceSchema.safeParse(readCookie(THEME_COOKIE)).data ?? "system";
}

export function writeThemePreference(preference: ThemePreference): void {
  writeCookie(THEME_COOKIE, preference, { maxAgeSeconds: THEME_COOKIE_MAX_AGE_SECONDS });
}
