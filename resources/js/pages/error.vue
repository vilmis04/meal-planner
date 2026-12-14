<script setup lang="ts">
import AuthLayout from "~/layouts/auth.vue";

// The server renders this page for a missing page or a failure. It has no navigation, so it uses the auth layout's
// hero with the theme toggle and the language switcher.
defineOptions({ name: "ErrorPage", layout: AuthLayout });

const NOT_FOUND_STATUS = 404;

const { error } = defineProps<{ error: { status: number; message: string } }>();

const { t } = useI18n();

const messageKey = computed(() => (error.status === NOT_FOUND_STATUS ? "error.notFound" : "error.generic"));

useHead({ title: () => t("error.pageTitle") });

function handleHome() {
  return navigateTo("/");
}
</script>

<template>
  <v-card :class="$style.card" variant="flat" border>
    <h2 :class="$style.title">{{ t(`${messageKey}.title`) }}</h2>
    <p :class="$style.text">{{ t(`${messageKey}.text`) }}</p>
    <v-btn color="primary" variant="flat" size="large" block @click="handleHome">
      {{ t("error.home") }}
    </v-btn>
  </v-card>
</template>

<style module>
.card {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-4);
  border-radius: 20px;
}

.title {
  margin: 0;
  font-size: 20px;
  font-weight: 700;
}

.text {
  margin: 0;
  color: var(--color-muted);
  line-height: 1.5;
}
</style>
