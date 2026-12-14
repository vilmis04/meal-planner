import { deleteCookie, readCookie, writeCookie } from "~/compat/cookie";
import type { UnsavedProfileSetting } from "~/types/profile.types";

// Remembers that a setting (the language or the theme) was changed while signed out, so signing in saves it to the
// profile instead of the profile's value replacing it. A session cookie (`locale-unsaved`, `theme-unsaved`): it
// survives the Google sign-in redirect, but not the end of the browser session.
export function useUnsavedProfileChoice(setting: UnsavedProfileSetting) {
  const cookieName = `${setting}-unsaved`;
  // One state per setting, so the profile setup and the switchers read the same value.
  const hasUnsavedChoice = useState(cookieName, () => readCookie(cookieName) === "true");

  const markUnsaved = (): void => {
    hasUnsavedChoice.value = true;
    writeCookie(cookieName, "true");
  };

  const clear = (): void => {
    hasUnsavedChoice.value = false;
    deleteCookie(cookieName);
  };

  return { hasUnsavedChoice: readonly(hasUnsavedChoice), markUnsaved, clear };
}
