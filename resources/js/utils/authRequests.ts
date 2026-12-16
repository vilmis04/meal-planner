import { z } from "zod";
import { sendJsonRequest } from "~/compat/fetch";

export interface AuthError {
  code?: string;
}

export interface AuthResponse {
  error: AuthError | null;
}

interface Credentials {
  email: string;
  password: string;
}

interface NewPassword {
  token: string;
  email: string;
  password: string;
}

// The sign-in endpoints answer { error: null } or { error: { code } }, with Supabase Auth's codes (getAuthErrorKey).
const authAnswerSchema = z.object({ error: z.object({ code: z.string() }).nullable() });

const GOOGLE_REDIRECT_PATH = "/auth/google/redirect";

export function signInWithPassword(credentials: Credentials): Promise<AuthResponse> {
  return sendAuthRequest("/login", credentials);
}

export function signUp(credentials: Credentials): Promise<AuthResponse> {
  return sendAuthRequest("/register", credentials);
}

// Answers the same whether or not the email has an account, so the form reveals nothing.
export function sendPasswordResetLink(email: string): Promise<AuthResponse> {
  return sendAuthRequest("/forgot-password", { email });
}

// Sets the new password from a reset link and signs the user in.
export function resetPassword(newPassword: NewPassword): Promise<AuthResponse> {
  return sendAuthRequest("/reset-password", newPassword);
}

export function signOut(): Promise<AuthResponse> {
  return sendAuthRequest("/logout", {});
}

// Leaves for Google; a failure comes back as /login?error=oauth, so there is nothing to answer here.
export function signInWithGoogle(nextPath: string): void {
  const query = nextPath === "/" ? "" : `?${new URLSearchParams({ next: nextPath })}`;
  window.location.assign(`${GOOGLE_REDIRECT_PATH}${query}`);
}

async function sendAuthRequest(url: string, body: unknown): Promise<AuthResponse> {
  try {
    const response = await sendJsonRequest(url, { method: "POST", body });
    const answer = authAnswerSchema.safeParse(await response.json().catch(() => null));
    if (answer.success && (response.ok || answer.data.error)) {
      return { error: answer.data.error };
    }
    return { error: {} };
  } catch (error) {
    console.error("The sign-in request failed", error);
    return { error: {} };
  }
}
