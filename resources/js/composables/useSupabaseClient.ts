import { dataClient } from "~/compat/dataClient";
import type { DataClient } from "~/compat/dataClient";

// The data gateway client, with the supabase-js query API the composables were written against. The name is kept
// from the Supabase version so its many callers did not change.
export function useSupabaseClient(): DataClient {
  return dataClient;
}
