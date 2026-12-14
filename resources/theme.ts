import type { ThemeDefinition } from "vuetify";

// The app's only colors (X1d), outside resources/js so `npm run theme:check` refuses colors anywhere else. Vuetify
// exposes each as --v-theme-<name> on :root, and resources/js/assets/css/theme.css aliases those for CSS modules.
export const THEMES: Record<"light" | "dark", ThemeDefinition> = {
  light: {
    dark: false,
    colors: {
      primary: "#0B6B43",
      secondary: "#9A5B00",
      background: "#F4F6F3",
      surface: "#FFFFFF",
      error: "#B8382A",
      warning: "#9A5B00",
      info: "#2563EB",
      success: "#0B6B43",
      hero: "#0A4D31",
      "on-hero": "#FFFFFF",
      muted: "#5A6B62",
      border: "#DDE4DE",
    },
  },
  dark: {
    dark: true,
    colors: {
      primary: "#6FD39C",
      "on-primary": "#062A1A",
      secondary: "#F2B544",
      background: "#0D1612",
      surface: "#15211B",
      error: "#F08A7C",
      warning: "#F2B544",
      info: "#60A5FA",
      success: "#6FD39C",
      hero: "#0E4A31",
      "on-hero": "#F1F7F3",
      muted: "#98AA9F",
      border: "#26382F",
    },
  },
};
