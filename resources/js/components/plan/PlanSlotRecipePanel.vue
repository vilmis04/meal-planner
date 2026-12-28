<script setup lang="ts">
// The recipe planned for a slot, opened by tapping the meal on the plan. Changing it is a step from here: "Change
// recipe" asks the page to show the picker (PlanSlotPickerPanel) in the same frame. A past plan offers no change.
defineProps<{
  recipeId: string | null;
  // The slot's day, and who eats from a household plan: "Tue 3 Nov · for Ana, Monika".
  context: string;
  canChange: boolean;
}>();

const emit = defineEmits<{
  change: [];
  close: [];
}>();

const { t } = useI18n();
</script>

<template>
  <div :class="$style.panel" data-testid="slot-recipe">
    <header :class="$style.header">
      <span :class="$style.context" data-testid="slot-recipe-context">{{ context }}</span>
      <v-btn
        icon="mdi-close"
        variant="text"
        :aria-label="t('plan.slot.close')"
        data-testid="slot-recipe-close"
        @click="emit('close')"
      />
    </header>
    <PlanSlotRecipePreview :recipe-id="recipeId" :class="$style.recipe">
      <template v-if="canChange" #actions>
        <v-btn
          color="primary"
          variant="flat"
          size="large"
          prepend-icon="mdi-swap-horizontal"
          :class="$style.change"
          data-testid="slot-recipe-change"
          @click="emit('change')"
        >
          {{ t("plan.slot.change") }}
        </v-btn>
      </template>
    </PlanSlotRecipePreview>
  </div>
</template>

<style module>
.panel {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-height: 0;
}

.header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-1) var(--space-2) var(--space-1) var(--space-3);
  border-bottom: 1px solid rgb(var(--v-theme-border));
}

.context {
  min-width: 0;
  color: var(--color-muted);
  font-size: 14px;
  font-weight: 600;
  overflow-wrap: anywhere;
}

.recipe {
  flex: 1 1 auto;
}

.change {
  text-transform: none;
}

@media (min-width: 960px) {
  .header {
    padding-left: var(--space-5);
  }
}
</style>
