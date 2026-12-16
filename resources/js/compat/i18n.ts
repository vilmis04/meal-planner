/*
 * vue-i18n with the API the components were written against (@nuxtjs/i18n's useI18n: locales, localeProperties and
 * setLocale on top of vue-i18n's own). The chosen language is kept in the `locale` cookie, which the server reads to
 * render <html lang> (appearance.Locale).
 */
import { computed } from "vue";
import { createI18n } from "vue-i18n";
import type { I18nOptions } from "vue-i18n";
import { en as vuetifyEn, lt as vuetifyLt } from "vuetify/locale";
import en from "../../../i18n/locales/en.json";
import lt from "../../../i18n/locales/lt.json";
import { selectLithuanianPluralForm } from "../../../i18n/pluralRules";
import type { LocaleCode } from "~/types/profile.types";
import { writeCookie } from "./cookie";

// Each name is written in its own language. The codes match LOCALE_CODES (utils/profile.ts).
export const LOCALES = [
  { code: "en", language: "en-US", name: "English" },
  { code: "lt", language: "lt-LT", name: "Lietuvių" },
] as const satisfies readonly { code: LocaleCode; language: string; name: string }[];

const DEFAULT_LOCALE: LocaleCode = "en";
const LOCALE_COOKIE = "locale";
const LOCALE_COOKIE_MAX_AGE_SECONDS = 60 * 60 * 24 * 365;

// Keyed by plain strings, as Vuetify's vue-i18n adapter expects of the instance it is given.
const messages: NonNullable<I18nOptions["messages"]> = {
  // Vuetify's own text (clear buttons, pagination, "Loading…") is read through vue-i18n under `$vuetify`.
  en: { ...en, $vuetify: vuetifyEn },
  lt: { ...lt, $vuetify: vuetifyLt },
};

export const i18n = createI18n({
  legacy: false,
  locale: readInitialLocale(),
  // A key missing from Lithuanian shows the English text instead of the key (`npm run i18n:check` refuses it).
  fallbackLocale: DEFAULT_LOCALE,
  pluralRules: { lt: selectLithuanianPluralForm },
  messages,
});

const locales = computed(() => [...LOCALES]);
const locale = computed<LocaleCode>({
  get: () => LOCALES.find(({ code }) => code === i18n.global.locale.value)?.code ?? DEFAULT_LOCALE,
  set: (code) => {
    i18n.global.locale.value = code;
  },
});
const localeProperties = computed(() => LOCALES.find(({ code }) => code === locale.value) ?? LOCALES[0]);

// Every component shares the app's one set of messages, so this works outside components too.
export function useI18n() {
  const { t, te } = i18n.global;

  return { t, te, locale, locales, localeProperties, setLocale };
}

export async function setLocale(code: LocaleCode): Promise<void> {
  i18n.global.locale.value = code;
  writeCookie(LOCALE_COOKIE, code, { maxAgeSeconds: LOCALE_COOKIE_MAX_AGE_SECONDS });
  document.documentElement.lang = localeProperties.value.language;
}

// The server picked the language for <html lang> from the cookie or the browser's languages; the app starts in it.
function readInitialLocale(): LocaleCode {
  const language = document.documentElement.lang;
  return LOCALES.find((locale) => locale.language === language)?.code ?? DEFAULT_LOCALE;
}
