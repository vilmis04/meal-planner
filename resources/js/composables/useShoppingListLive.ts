import { usePage } from "@inertiajs/vue3";
import { getEcho } from "~/plugins/echo";
import type { ShoppingListLiveHandlers, ShoppingListLiveStatus } from "~/types/shoppingList.types";

// Live updates of one shopping list (G6) over the websocket server. The database records every change to the list's
// lines, their purchases (G7: the shop of a bought line) and the list row (the plan changed, or the list was rebuilt),
// and the server sends each, once committed, on the list's private channel (`shopping-list.{id}`), which only members
// of the plan's household may join. Each comes as Supabase Realtime sent it ({ eventType, new, old }), so the page
// handles them as it did then. A write that changes a list a lot (a rebuild) comes as one "refresh" instead, and the
// page reads the list again.
// Changes can be missed while the page is not subscribed (before the first subscription, while reconnecting, or while
// a phone sleeps with the tab in the background), so the page catches up each time it subscribes and each time the tab
// comes back. The channel is left when the page goes.
const ITEM_EVENT = ".item";
const PURCHASE_EVENT = ".purchase";
const LIST_EVENT = ".list";
const REFRESH_EVENT = ".refresh";

export function useShoppingListLive(listId: () => string | null, handlers: ShoppingListLiveHandlers) {
  const page = usePage();
  const status = ref<ShoppingListLiveStatus>("connecting");
  let channelName: string | null = null;

  const handleItemPayload = (payload: unknown) => {
    const result = remoteShoppingItemChangeSchema.safeParse(payload);
    if (!result.success) {
      console.error("Unexpected shopping item change", result.error);
      handlers.onCatchUp();
      return;
    }
    if (result.data.kind === "upsert" && result.data.listId !== listId()) {
      return;
    }
    handlers.onItemChange(result.data);
  };

  const handlePurchasePayload = (payload: unknown) => {
    const result = remotePurchaseChangeSchema.safeParse(payload);
    if (!result.success) {
      console.error("Unexpected purchase change", result.error);
      handlers.onCatchUp();
      return;
    }
    if (result.data.kind === "purchase_upsert" && result.data.listId !== listId()) {
      return;
    }
    handlers.onItemChange(result.data);
  };

  const handleListPayload = (payload: unknown) => {
    const result = remoteShoppingListChangeSchema.safeParse(payload);
    if (!result.success) {
      console.error("Unexpected shopping list change", result.error);
      handlers.onCatchUp();
      return;
    }
    if (result.data.listId === listId()) {
      handlers.onListChange(result.data);
    }
  };

  const handleVisibilityChange = () => {
    if (document.visibilityState === "visible") {
      handlers.onCatchUp();
    }
  };

  // The connection dropped: the channel is subscribed again by itself once it is back.
  const handleConnectionChange = ({ current }: { current: string }) => {
    if (current !== "connected" && channelName !== null) {
      status.value = "reconnecting";
    }
  };

  const subscribe = (currentListId: string) => {
    const echo = getEcho(page.props);
    if (!echo) {
      status.value = "reconnecting";
      return;
    }

    const name = `shopping-list.${currentListId}`;
    channelName = name;
    echo
      .private(name)
      .listen(ITEM_EVENT, handleItemPayload)
      .listen(PURCHASE_EVENT, handlePurchasePayload)
      .listen(LIST_EVENT, handleListPayload)
      .listen(REFRESH_EVENT, () => handlers.onCatchUp())
      .subscribed(() => {
        // A channel this page already let go of is not this page's status any more.
        if (channelName !== name) {
          return;
        }
        status.value = "live";
        handlers.onCatchUp();
      })
      .error((error: unknown) => {
        if (channelName !== name) {
          return;
        }
        console.warn("Live updates of the shopping list paused", error);
        status.value = "reconnecting";
      });
  };

  const unsubscribe = () => {
    if (channelName !== null) {
      getEcho(page.props)?.leave(channelName);
      channelName = null;
    }
  };

  onMounted(() => {
    document.addEventListener("visibilitychange", handleVisibilityChange);
    getEcho(page.props)?.connector.pusher.connection.bind("state_change", handleConnectionChange);
    watch(
      listId,
      (currentListId) => {
        unsubscribe();
        status.value = "connecting";
        if (currentListId !== null) {
          subscribe(currentListId);
        }
      },
      { immediate: true },
    );
  });

  onBeforeUnmount(() => {
    document.removeEventListener("visibilitychange", handleVisibilityChange);
    getEcho(page.props)?.connector.pusher.connection.unbind("state_change", handleConnectionChange);
    unsubscribe();
  });

  return { status: readonly(status) };
}
