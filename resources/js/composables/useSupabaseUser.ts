import { usePage } from "@inertiajs/vue3";
import { z } from "zod";

const sessionUserSchema = z.object({ id: z.string(), email: z.string() });
const sharedAuthSchema = z.object({ auth: z.object({ user: sessionUserSchema }) });

export type SessionUser = z.infer<typeof sessionUserSchema>;

// The signed-in user the server shares with every page (auth.user), or null for a guest. The name is kept from the
// Supabase version so its many callers did not change; the user now comes from the app's own session.
export function useSupabaseUser() {
  const page = usePage();
  return computed(() => readSessionUser(page.props));
}

export function readSessionUser(pageProps: unknown): SessionUser | null {
  return sharedAuthSchema.safeParse(pageProps).data?.auth.user ?? null;
}
