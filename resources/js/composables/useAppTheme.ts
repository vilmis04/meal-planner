import { vuetify } from "~/plugins/vuetify";
import type { ThemePreference } from "~/types/profile.types";

// The chosen theme ("light", "dark" or "system", which Vuetify resolves from the OS setting and follows live), kept
// in the `theme` cookie so the server paints the first frame in it.
const preference = ref<ThemePreference>(readThemePreference());

export function useAppTheme() {
  // Vuetify's useTheme() only works inside components; this also runs in the app's setup.
  const theme = vuetify.theme;
  const isDark = computed(() => theme.current.value.dark);

  const setPreference = (next: ThemePreference): void => {
    preference.value = next;
    writeThemePreference(next);
    theme.change(next);
  };

  return { preference: readonly(preference), isDark, setPreference };
}

// <html> carries the rendered theme, so the canvas and scrollbars match it (the server set them for the first paint).
export function syncRootColorScheme(): void {
  watch(
    () => vuetify.theme.global.name.value,
    (name) => {
      document.documentElement.dataset.theme = name;
      document.documentElement.dataset.themePreference = preference.value;
      document.documentElement.style.colorScheme = name;
    },
    { immediate: true },
  );
}
