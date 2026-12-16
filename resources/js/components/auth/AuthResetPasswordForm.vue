<script setup lang="ts">
import type { SubmitEventPromise } from "vuetify";

const { token, email } = defineProps<{ token: string; email: string }>();

const { t } = useI18n();
const rules = useAuthFieldRules();
const { isSubmitting, errorKey, submit } = useAuthForm();

const password = ref("");
const confirmPassword = ref("");

async function handleSubmit(event: SubmitEventPromise) {
  const { valid } = await event;
  if (!valid) {
    return;
  }

  // Setting the password signs the user in, so they land home.
  const response = await submit(() => resetPassword({ token, email, password: password.value }));

  if (response) {
    await navigateTo("/");
  }
}
</script>

<template>
  <v-form :class="$style.form" @submit.prevent="handleSubmit">
    <AuthPasswordField
      v-model="password"
      :label="t('auth.fields.newPassword')"
      :rules="[rules.required, rules.minPasswordLength]"
      autocomplete="new-password"
    />
    <AuthPasswordField
      v-model="confirmPassword"
      :label="t('auth.fields.confirmPassword')"
      :rules="[rules.required, rules.matches(() => password)]"
      autocomplete="new-password"
    />
    <v-alert v-if="errorKey" type="error" variant="tonal" density="compact">
      {{ t(errorKey) }}
    </v-alert>
    <v-btn type="submit" color="primary" size="large" block :loading="isSubmitting">
      {{ t("auth.resetPassword.submit") }}
    </v-btn>
  </v-form>
</template>

<style module>
.form {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}
</style>
