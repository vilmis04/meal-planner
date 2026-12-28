<script setup lang="ts">
import type { RecipeLoadResult } from "~/types/recipe.types";

// A recipe in full inside the plan's slot dialog: its ingredients, method, protein swap and nutrition as on its own
// page, with actions at the foot. Shown for a planned meal (PlanSlotRecipePanel) and beside the wide picker's list for
// the recipe selected there (X4).
const { recipeId } = defineProps<{ recipeId: string | null }>();

const { t, locale } = useI18n();
const { loadRecipe } = useRecipes();

// Recipes already read are kept while the picker is open, so going back and forth between two is instant.
const results = shallowRef(new Map<string, RecipeLoadResult>());
const isLoading = ref(false);

watch(
  () => recipeId,
  async (id) => {
    if (id === null || results.value.has(id)) {
      return;
    }
    isLoading.value = true;
    const result = await loadRecipe(id);
    results.value = new Map(results.value).set(id, result);
    isLoading.value = false;
  },
  { immediate: true },
);

const result = computed(() => (recipeId === null ? null : (results.value.get(recipeId) ?? null)));
const recipe = computed(() =>
  result.value?.status === "found" ? localizeRecipe(result.value.recipe, locale.value) : null,
);
</script>

<template>
  <section :class="$style.preview">
    <div :class="$style.body">
      <p v-if="recipeId === null" :class="$style.hint" data-testid="slot-picker-preview-hint">
        {{ t("plan.slot.preview.choose") }}
      </p>
      <RecipeDetail v-else-if="recipe" :key="recipe.id" :recipe="recipe" />
      <v-alert v-else-if="result && result.status !== 'found'" type="error" variant="tonal" data-testid="slot-recipe-failed">
        {{ t("recipes.errors.detailLoadFailed") }}
      </v-alert>
      <div v-else-if="isLoading" :class="$style.loading">
        <v-progress-circular indeterminate color="primary" size="28" />
      </div>
    </div>
    <footer v-if="$slots.actions && recipeId !== null" :class="$style.actions">
      <slot name="actions" />
    </footer>
  </section>
</template>

<style module>
.preview {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  background: var(--color-background);
}

.body {
  flex: 1 1 auto;
  min-height: 0;
  padding: var(--space-3);
  overflow-y: auto;
}

.hint {
  margin: 0;
  padding: var(--space-6) var(--space-3);
  color: var(--color-muted);
  text-align: center;
}

.loading {
  display: grid;
  place-items: center;
  padding: var(--space-6);
}

.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: var(--space-2);
  padding: var(--space-3);
  padding-bottom: calc(var(--space-3) + env(safe-area-inset-bottom, 0px));
  border-top: 1px solid rgb(var(--v-theme-border));
  background: var(--color-surface);
}

@media (min-width: 960px) {
  .body {
    padding: var(--space-4) var(--space-5);
  }

  .actions {
    padding-inline: var(--space-5);
  }
}
</style>
