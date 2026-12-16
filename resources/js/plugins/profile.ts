import { setLocale } from "~/compat/i18n";
import type { Profile, ProfileChanges } from "~/types/profile.types";

// Keeps the signed-in user's profile loaded and makes its theme and language win over the cookies, so settings follow
// the user to a new device or browser. A theme or language chosen while signed out is the exception: it is saved to the
// profile instead (resolveProfileChoice). Resolves once the first page's user (initialUserId: the app is not mounted
// yet, so useSupabaseUser() cannot see it) has their profile applied.
export async function setupProfileSync(initialUserId: string | undefined): Promise<void> {
  const user = useSupabaseUser();
  const { profile, load, update, clear } = useProfile();
  const { clear: clearRatings } = useRecipeRatings();
  const { preference, setPreference } = useAppTheme();
  const { locale } = useI18n();
  const unsavedLocale = useUnsavedProfileChoice("locale");
  const unsavedTheme = useUnsavedProfileChoice("theme");

  const applyProfile = async ({ theme, locale: profileLocale }: Readonly<Profile>): Promise<void> => {
    const themeChoice = resolveProfileChoice({
      profileValue: theme,
      activeValue: preference.value,
      hasUnsavedChoice: unsavedTheme.hasUnsavedChoice.value,
    });
    if (themeChoice.value !== preference.value) {
      setPreference(themeChoice.value);
    }

    const localeChoice = resolveProfileChoice({
      profileValue: profileLocale,
      activeValue: locale.value,
      hasUnsavedChoice: unsavedLocale.hasUnsavedChoice.value,
    });
    if (localeChoice.value !== locale.value) {
      await setLocale(localeChoice.value);
    }

    const changes: ProfileChanges = {
      ...(themeChoice.isSaveNeeded && { theme: themeChoice.value }),
      ...(localeChoice.isSaveNeeded && { locale: localeChoice.value }),
    };
    // A failed save keeps the marks, so the next sign-in or page load tries again.
    const isSaved = Object.keys(changes).length === 0 || (await update(changes));
    if (!isSaved) {
      return;
    }
    for (const { hasUnsavedChoice, clear: clearUnsavedChoice } of [unsavedTheme, unsavedLocale]) {
      if (hasUnsavedChoice.value) {
        clearUnsavedChoice();
      }
    }
  };

  let syncedUserId: string | undefined;
  const syncWithUser = async (userId: string | undefined): Promise<void> => {
    syncedUserId = userId;
    if (!userId) {
      clear();
      return;
    }
    if (profile.value?.id !== userId) {
      await load(userId);
    }
    if (profile.value) {
      await applyProfile(profile.value);
    }
  };

  watch(
    () => user.value?.id,
    (userId) => {
      // The first page's user, already synced, arriving once the app mounts.
      if (userId === syncedUserId) {
        return;
      }
      // Ratings are private to one user: the next account must never see the previous one's.
      clearRatings();
      return syncWithUser(userId);
    },
  );

  await syncWithUser(initialUserId);
}
