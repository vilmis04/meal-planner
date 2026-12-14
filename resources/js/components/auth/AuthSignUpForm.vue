<script setup lang="ts">
import type { SubmitEventPromise } from "vuetify";

const { t } = useI18n();
const rules = useAuthFieldRules();
const { isSubmitting, errorKey, submit } = useAuthForm();
const nextPath = useAuthNextPath();

const email = ref("");
const password = ref("");
const confirmPassword = ref("");

// A new account is signed in at once: no email confirmation is asked for.
async function handleSubmit(event: SubmitEventPromise) {
  const { valid } = await event;
  if (!valid) {
    return;
  }

  const response = await submit(() => signUp({ email: email.value, password: password.value }));

  if (response) {
    await navigateTo(nextPath.value);
  }
}
</script>

<template>
  <v-form :class="$style.form" @submit.prevent="handleSubmit">
    <AuthEmailField v-model="email" />
    <AuthPasswordField
      v-model="password"
      :label="t('auth.fields.password')"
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
      {{ t("auth.signUp.submit") }}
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
