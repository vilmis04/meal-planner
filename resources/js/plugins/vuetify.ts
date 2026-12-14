import "@mdi/font/css/materialdesignicons.css";
import "vuetify/styles";
import { createVuetify } from "vuetify";
import { createVueI18nAdapter } from "vuetify/locale/adapters/vue-i18n";
import { useI18n as useVueI18n } from "vue-i18n";
import { DISPLAY_THRESHOLDS } from "#shared/utils/layoutBreakpoints";
import { i18n } from "~/compat/i18n";
import { readThemePreference } from "~/utils/themePreference";
import { THEMES } from "../../theme";

export const vuetify = createVuetify({
  // The layout breakpoints (X4), so useDisplay() and Vuetify's components change where the CSS does. Below md is
  // "mobile": the bottom navigation, bottom sheets and one column.
  display: {
    mobileBreakpoint: "md",
    thresholds: DISPLAY_THRESHOLDS,
  },
  locale: {
    adapter: createVueI18nAdapter({ i18n, useI18n: useVueI18n }),
  },
  theme: {
    // "system" follows the OS setting live.
    defaultTheme: readThemePreference(),
    themes: THEMES,
  },
});
