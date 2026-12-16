<script setup lang="ts">
const { t } = useI18n();
const nextPath = useAuthNextPath();
const isRedirecting = ref(false);

// Leaves for Google and comes back to the page the user came for, such as an invite link. Failures come back as
// /login?error=oauth, so there is no error to show here.
function handleClick() {
  isRedirecting.value = true;
  signInWithGoogle(nextPath.value);
}
</script>

<template>
  <div :class="$style.wrapper">
    <div :class="$style.divider">
      <v-divider />
      <span>{{ t("auth.or") }}</span>
      <v-divider />
    </div>
    <v-btn
      variant="outlined"
      size="large"
      block
      prepend-icon="mdi-google"
      :loading="isRedirecting"
      @click="handleClick"
    >
      {{ t("auth.continueWithGoogle") }}
    </v-btn>
  </div>
</template>

<style module>
.wrapper {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  margin-top: var(--space-3);
}

.divider {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  color: var(--color-muted);
  font-size: 14px;
}
</style>
