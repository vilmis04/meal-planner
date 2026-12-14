import Echo from "laravel-echo";
import Pusher from "pusher-js";
import type { ChannelAuthorizationCallback } from "pusher-js";
import { z } from "zod";
import { sendJsonRequest } from "~/compat/fetch";

// Where the browser reaches the websocket server (Reverb), as the server shares it with every page (`broadcasting`).
// Without a key the app has no websocket server, and pages simply get no live updates.
const broadcastingSchema = z.object({
  key: z.string().min(1),
  host: z.string().min(1),
  port: z.number().int().positive(),
  scheme: z.enum(["http", "https"]),
});

const channelAuthorizationSchema = z.object({ auth: z.string(), channel_data: z.string().optional() });

const CHANNEL_AUTH_URL = "/broadcasting/auth";

let echo: Echo<"reverb"> | null = null;

export function getEcho(sharedProps: unknown): Echo<"reverb"> | null {
  if (echo) {
    return echo;
  }

  const broadcasting = z.object({ broadcasting: broadcastingSchema }).safeParse(sharedProps).data?.broadcasting;
  if (!broadcasting) {
    return null;
  }

  echo = new Echo({
    broadcaster: "reverb",
    Pusher,
    key: broadcasting.key,
    wsHost: broadcasting.host,
    wsPort: broadcasting.port,
    wssPort: broadcasting.port,
    forceTLS: broadcasting.scheme === "https",
    enabledTransports: ["ws", "wss"],
    // Events are listened to by the names they are sent with.
    namespace: false,
    // Asked at each subscription, so the CSRF token is the current one (signing in replaces it).
    channelAuthorization: {
      endpoint: CHANNEL_AUTH_URL,
      transport: "ajax",
      customHandler: ({ socketId, channelName }, callback) => {
        void authorizeChannel(socketId, channelName, callback);
      },
    },
  });

  return echo;
}

async function authorizeChannel(socketId: string, channelName: string, callback: ChannelAuthorizationCallback) {
  try {
    const response = await sendJsonRequest(CHANNEL_AUTH_URL, {
      method: "POST",
      body: { socket_id: socketId, channel_name: channelName },
    });
    const answer = channelAuthorizationSchema.safeParse(await response.json().catch(() => null));
    if (!response.ok || !answer.success) {
      callback(new Error(`Channel authorization failed with status ${response.status}`), null);
      return;
    }
    callback(null, answer.data);
  } catch (error) {
    callback(error instanceof Error ? error : new Error(String(error)), null);
  }
}
