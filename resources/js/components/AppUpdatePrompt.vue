<script setup lang="ts">
import { usePwaUpdate } from "~/plugins/pwa";

// Offers a deployed new version (X5). It never reloads by itself: a half-typed change is the person's to finish first.
const { t } = useI18n();
const { isUpdateAvailable, applyUpdate } = usePwaUpdate();
const isDismissed = ref(false);
</script>

<template>
  <v-snackbar
    :model-value="isUpdateAvailable && !isDismissed"
    :timeout="-1"
    location="bottom"
    :class="$style.snackbar"
    data-testid="app-update-prompt"
  >
    {{ t("app.update.available") }}
    <template #actions>
      <v-btn variant="text" @click="isDismissed = true">{{ t("app.update.later") }}</v-btn>
      <v-btn color="primary" variant="flat" data-testid="app-update-reload" @click="applyUpdate">
        {{ t("app.update.reload") }}
      </v-btn>
    </template>
  </v-snackbar>
</template>

<style module>
/* On phones the navigation bar sits along the bottom edge: keep the offer above it. */
@media (max-width: 959.98px) {
  .snackbar {
    margin-bottom: var(--nav-height);
  }
}
</style>
