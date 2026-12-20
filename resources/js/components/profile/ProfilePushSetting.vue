<script setup lang="ts">
// Push notifications on this device (X5): shown only while the server has push on. On an iPhone or iPad in Safari it
// explains that the app has to be added to the Home Screen first; a browser block points to the site settings.
const { t } = useI18n();
const { show } = useAppSnackbar();
const { support, isAvailable, state, isBusy, refresh, enable, disable } = usePushNotifications();

// The switch's own value, put back to the real state after every attempt: a refused or failed change would otherwise
// leave it showing the position the person tapped.
const isSwitchOn = ref(false);
watch(state, (next) => (isSwitchOn.value = next === "on"), { immediate: true });

onMounted(() => void refresh());

const hint = computed(() => {
  if (support === "needs-install") {
    return t("profile.push.needsInstall");
  }
  if (state.value === "denied") {
    return t("profile.push.denied");
  }
  return state.value === "on" ? t("profile.push.on") : t("profile.push.off");
});

async function handleChange(isOn: boolean | null) {
  isSwitchOn.value = Boolean(isOn);
  const result = isOn ? await enable() : await disable();
  isSwitchOn.value = state.value === "on";
  if (result === "failed") {
    show("profile.push.failed", "error");
  } else if (result === "done") {
    show(isOn ? "profile.push.enabled" : "profile.push.disabled", "success");
  }
}
</script>

<template>
  <section v-if="isAvailable" :class="$style.section" data-testid="profile-push">
    <h2 :class="$style.title">{{ t("profile.push.title") }}</h2>
    <v-card variant="flat" border :class="$style.card">
      <v-list-item :class="$style.item" prepend-icon="mdi-bell-outline">
        <v-list-item-title :class="$style.label">{{ t("profile.push.label") }}</v-list-item-title>
        <v-list-item-subtitle :class="$style.hint" data-testid="profile-push-hint">{{ hint }}</v-list-item-subtitle>
        <template #append>
          <v-switch
            :model-value="isSwitchOn"
            :disabled="support !== 'supported' || state === 'denied'"
            :loading="isBusy"
            :aria-label="t('profile.push.label')"
            color="primary"
            hide-details
            inset
            data-testid="profile-push-switch"
            @update:model-value="handleChange"
          />
        </template>
      </v-list-item>
    </v-card>
  </section>
</template>

<style module>
.section {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.title {
  margin: 0;
  padding-inline: var(--space-1);
  font-size: 17px;
  font-weight: 700;
}

.card {
  border-radius: var(--radius-lg);
}

.item {
  padding-block: var(--space-2);
}

/* Keeps a wrapped hint clear of the switch. */
.item :global(.v-list-item__append) {
  padding-inline-start: var(--space-2);
}

.label {
  white-space: normal;
}

/* The hints are a sentence or two: let them wrap instead of cutting them off on a phone. */
.hint {
  white-space: normal;
  -webkit-line-clamp: unset;
  line-clamp: unset;
}
</style>
