import type { AuthError } from "~/utils/authRequests";

const GENERIC_AUTH_ERROR_KEY = "auth.errors.generic";

// Supabase Auth's codes (https://supabase.com/docs/guides/auth/debugging/error-codes), which the server's sign-in
// endpoints answer with too (handlers/authjson). Some only Supabase sent; they stay for the messages they map to.
const ERROR_KEY_BY_CODE: Partial<Record<string, string>> = {
  invalid_credentials: "auth.errors.invalidCredentials",
  user_already_exists: "auth.errors.userAlreadyExists",
  email_exists: "auth.errors.userAlreadyExists",
  weak_password: "auth.errors.weakPassword",
  email_address_invalid: "auth.errors.invalidEmail",
  validation_failed: "auth.errors.invalidEmail",
  over_request_rate_limit: "auth.errors.rateLimited",
  over_email_send_rate_limit: "auth.errors.rateLimited",
  signup_disabled: "auth.errors.signUpDisabled",
  same_password: "auth.errors.samePassword",
  session_not_found: "auth.errors.resetSessionExpired",
  session_expired: "auth.errors.resetSessionExpired",
};

export function getAuthErrorKey({ code }: AuthError): string {
  return (code && ERROR_KEY_BY_CODE[code]) || GENERIC_AUTH_ERROR_KEY;
}
