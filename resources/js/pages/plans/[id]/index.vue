<script setup lang="ts">
import type { GenerationMode } from "#shared/utils/mealPlan";
import type { PlanConstraints } from "#shared/utils/planAdjustment.types";
import type { SlotView } from "#shared/utils/slotPicker.types";
import type { MealPlanSlot, SnackSettings } from "~/types/mealPlan.types";

defineOptions({ name: "PlanPage" });

const { t, locale } = useI18n();
const route = useRoute();
const {
  loadPlan,
  deletePlan,
  updateSnackSettings,
  updateParticipants,
  setSlotRecipe,
  loadHatedRecipes,
  generate,
  swapSlot,
  setSlotsLocked,
  loadRecentRecipes,
  loadOverlappingPlans,
} = useMealPlans();
const { household, load: loadHousehold } = useHousehold();
const { recipes, loadFailed: recipesFailed, loadList: loadRecipes } = useRecipes();
const { ratings, isLoaded: isRatingLoaded, load: loadRatings } = useRecipeRatings();
const { profile } = useProfile();
const { isNutritionShown } = useNutritionVisibility();
const {
  nutritionByRecipe,
  loadFailed: nutritionFailed,
  load: loadNutrition,
  loadSwapNutrition,
} = useRecipeNutrition();
const { loadAvailability: loadAdjustmentAvailability } = usePlanAdjustment();
const { show } = useAppSnackbar();
const user = useSupabaseUser();
const today = useToday();

const id = String(route.params.id);
// The household gives the participant picker its members, with their names and diets. The recipe library gives
// slots their names and the slot picker its choices; who hates what gives the picker its warnings (E3).
// Adjusting by text (I3) is offered only when the server has an AI key.
const [
  { data: result, refresh: refreshPlan },
  { data: hatedResult, refresh: refreshHated },
  { data: isAdjustmentAvailable },
] = await Promise.all([
  useAsyncData(`plan-${id}`, () => loadPlan(id)),
  useAsyncData(`plan-hated-${id}`, () => loadHatedRecipes(id)),
  useAsyncData("plan-adjustment-availability", loadAdjustmentAvailability),
  callOnce("household", loadHousehold, { mode: "navigation" }),
  recipes.value ? undefined : loadRecipes(),
  // Calories and macros are read only for a user who asked to see them (F1).
  isNutritionShown.value && !nutritionByRecipe.value ? loadNutrition() : undefined,
]);

const plan = computed(() => (result.value?.status === "found" ? result.value.plan : null));

const { markPlanRead } = usePlanNotifications();
// Opening a plan the scheduled job made reads its notice (H3), so the home screen stops showing it. In the browser
// only: rendering the page changes nothing.
onMounted(() => {
  if (plan.value?.isCreatedAutomatically) {
    void markPlanRead(id);
  }
});
// The viewer's other plans for some of the same days (E7), once the plan's days are known. A plan's days never change.
const { data: overlappingResult } = await useAsyncData(`plan-overlapping-${id}`, () =>
  plan.value ? loadOverlappingPlans(plan.value) : Promise.resolve({ status: "loaded" as const, plans: [] }),
);
const range = computed(() =>
  plan.value ? formatPlanRange(plan.value.startDate, plan.value.endDate, locale.value) : "",
);

useHead({ title: () => range.value || t("plan.pageTitle") });

// A past plan is kept as it was (E6): it is shown, not changed. Current and upcoming plans can be edited.
const timeline = computed(() => (plan.value ? getPlanTimeline(plan.value.startDate, plan.value.endDate, today.value) : null));
const isReadOnly = computed(() => timeline.value === "past");
// "Household plan · 3 people", as in the week plan design; an individual plan is the owner's alone. A plan a schedule
// made adds "Created automatically" (H2), as the home design's draft notice says.
const kindLabel = computed(() => {
  if (!plan.value) {
    return "";
  }
  const parts = [t(`plan.kind.${plan.value.kind}`)];
  if (plan.value.kind === "household") {
    parts.push(t("plan.detail.people", getPlanServings(plan.value.participantIds)));
  }
  if (plan.value.isCreatedAutomatically) {
    parts.push(t("plan.createdAutomatically"));
  }
  return parts.join(" · ");
});

const isSaving = ref(false);

// From 1280px the plan's shopping list sits beside it (X4). Each saved change to what the list is made from bumps this,
// so the list catches up at once.
const isListBeside = useBreakpointUp("lg");
const listSourceVersion = ref(0);
const markListSourceChanged = () => {
  listSourceVersion.value += 1;
};

// The switch follows the tap at once; if nothing was saved, the previous options come back.
async function saveSnacks(change: Partial<SnackSettings>) {
  const current = plan.value;
  if (!current || isSaving.value) {
    return;
  }

  // useAsyncData data is a shallow ref, so the plan is replaced, not changed in place.
  result.value = { status: "found", plan: { ...current, ...change } };
  isSaving.value = true;
  const isSaved = await updateSnackSettings(current.id, change);
  isSaving.value = false;

  if (!isSaved) {
    result.value = { status: "found", plan: current };
    show("plan.snacks.saveFailed", "error");
    return;
  }
  markListSourceChanged();
}

const includeSnacks = computed({
  get: () => plan.value?.includeSnacks ?? true,
  set: (value: boolean) => saveSnacks({ includeSnacks: value }),
});
const snacksOnList = computed({
  get: () => plan.value?.snacksOnList ?? true,
  set: (value: boolean) => saveSnacks({ snacksOnList: value }),
});

// Same pattern for the participants: the count follows the tap, and a refused save puts the old set back.
async function saveParticipants(participantIds: string[]) {
  const current = plan.value;
  if (!current || isSaving.value) {
    return;
  }

  result.value = { status: "found", plan: { ...current, participantIds } };
  isSaving.value = true;
  const saved = await updateParticipants(current.id, participantIds);
  isSaving.value = false;

  if (!saved.isSaved) {
    result.value = { status: "found", plan: current };
    show(saved.errorKey, "error");
    // Someone left or was removed meanwhile, which also took them off this plan: show both as they are now.
    if (saved.errorKey === "plan.errors.participantNotMember") {
      await Promise.all([loadHousehold({ isSilent: true }), refreshPlan(), refreshHated()]);
    }
    return;
  }
  markListSourceChanged();
  // The hate warnings and recent recipes follow who eats from the plan.
  recentRecipes.value = null;
  await refreshHated();
}

const participantIds = computed({
  get: () => plan.value?.participantIds ?? [],
  set: (value: string[]) => saveParticipants(value),
});

// Slot picker (E3).
const viewerId = computed(() => user.value?.id ?? null);

// A household plan the viewer does not eat from leads to their own plan for those days, and their own plan to the
// household plan beside it (E7). Nothing is said when the other plans could not be read.
const alongside = computed(() => {
  if (!plan.value || !viewerId.value || overlappingResult.value?.status !== "loaded") {
    return null;
  }
  return getPlanAlongside(plan.value, overlappingResult.value.plans, viewerId.value, today.value);
});
// The viewer can rate a recipe opened from the plan, so their own hates follow their ratings once those are loaded.
const hated = computed(() => {
  if (hatedResult.value?.status !== "loaded") {
    return null;
  }
  const loaded = hatedResult.value.hated;
  const isViewerParticipant = viewerId.value !== null && plan.value?.participantIds.includes(viewerId.value);
  return ratings.value && viewerId.value && isViewerParticipant
    ? applyViewerRatings(loaded, ratings.value, viewerId.value)
    : loaded;
});
const hatedFailed = computed(() => hatedResult.value?.status === "failed");
const members = computed(() =>
  (household.value?.members ?? []).map((member) => ({ userId: member.userId, displayName: member.displayName })),
);
// "for Ana, Monika" above an opened slot: household plans only, in the household's member order.
const participantNames = computed(() => {
  if (plan.value?.kind !== "household") {
    return [];
  }
  const ids = new Set(plan.value.participantIds);
  return members.value.filter((member) => ids.has(member.userId)).map((member) => member.displayName);
});
const planDays = computed(() => (plan.value ? getPlanDays(plan.value.startDate, plan.value.dayCount) : []));

const pickerSlotId = ref<string | null>(null);
const pickerSlot = computed(() => plan.value?.slots.find((slot) => slot.id === pickerSlotId.value) ?? null);
const isPickerOpen = ref(false);
// What the open frame shows: the slot's recipe, or the picker to choose one.
const slotView = ref<SlotView>("picker");
const slotContext = computed(() => {
  const date = planDays.value[pickerSlot.value?.dayIndex ?? -1];
  if (!date) {
    return "";
  }
  const day = formatPlanDay(date, locale.value, { weekday: "short", day: "numeric", month: "short" });
  return participantNames.value.length
    ? t("plan.slot.headerFor", { day, names: formatList(participantNames.value, locale.value) })
    : day;
});
// From 960px the picker shows the selected recipe in full beside its list (X4).
const isPickerWide = useBreakpointUp("md");

// The picker's filters (E6). "Enjoyed" knows the viewer's own ratings only: everyone else's are private.
const enjoyedRecipeIds = computed(() =>
  ratings.value
    ? new Set(Object.keys(ratings.value).filter((recipeId) => ratings.value?.[recipeId] === "enjoy"))
    : null,
);
// "Fits all diets": each participant's diet, from the household (household plans) or the owner's profile.
const participantDiets = computed(() => {
  if (!plan.value) {
    return null;
  }
  if (plan.value.kind === "individual") {
    return profile.value ? [profile.value.diet] : null;
  }
  if (!household.value) {
    return null;
  }
  const ids = new Set(plan.value.participantIds);
  return household.value.members.filter((member) => ids.has(member.userId)).map((member) => member.diet);
});
// "Not recent": read when the picker first opens, and again after the participants change. Null hides the filter.
const recentRecipes = shallowRef<Map<string, string> | null>(null);

function showPicker() {
  slotView.value = "picker";
  const current = plan.value;
  if (current && recentRecipes.value === null) {
    loadRecentRecipes(current).then((recent) => {
      recentRecipes.value = recent;
    });
  }
}

function openSlot(slot: MealPlanSlot) {
  const view = getSlotView(slot, isReadOnly.value);
  if (view === null) {
    return;
  }
  pickerSlotId.value = slot.id;
  isPickerOpen.value = true;
  if (view === "picker") {
    showPicker();
  } else {
    slotView.value = view;
  }
  // The recipe shows the viewer's rating, and the picker filters by it.
  if (!isRatingLoaded.value) {
    loadRatings();
  }
}

// The slot (and, for a batch, the same meal on the following days) changes at once; a refused save puts the
// previous plan back, as for snacks and participants.
async function saveSlot(recipeId: string | null, fillDays: number) {
  const current = plan.value;
  const slot = pickerSlot.value;
  if (!current || !slot || isSaving.value) {
    return;
  }

  // A recipe chosen by hand is locked; an emptied slot is not (E5).
  const lastDay = slot.dayIndex + fillDays - 1;
  const slots = current.slots.map((candidate) =>
    candidate.mealType === slot.mealType && candidate.dayIndex >= slot.dayIndex && candidate.dayIndex <= lastDay
      ? { ...candidate, recipeId, isLocked: recipeId !== null, fillNote: null }
      : candidate,
  );
  result.value = { status: "found", plan: { ...current, slots } };
  isSaving.value = true;
  const saved = await setSlotRecipe(slot.id, recipeId, fillDays);
  isSaving.value = false;

  if (!saved.isSaved) {
    result.value = { status: "found", plan: current };
    show(saved.errorKey, "error");
    return;
  }

  markListSourceChanged();
  isPickerOpen.value = false;
  show(recipeId === null ? "plan.slot.cleared" : fillDays > 1 ? "plan.slot.savedBatch" : "plan.slot.saved", "success");
}

const chooseRecipe = (recipeId: string, fillDays: number) => saveSlot(recipeId, fillDays);
const clearSlot = () => saveSlot(null, 1);

// Swap (E5): another recipe the generator's rules allow, for the slot in the picker and its batch's other days. The
// picker stays open on the new choice, so the user can swap again.
const isSwapping = ref(false);

async function swapPickerSlot() {
  const current = plan.value;
  const slot = pickerSlot.value;
  if (!current || !slot || isSaving.value) {
    return;
  }

  isSaving.value = true;
  isSwapping.value = true;
  const swapped = await swapSlot(current.id, slot.id);
  await refreshPlan();
  isSwapping.value = false;
  isSaving.value = false;

  if (swapped.isSwapped) {
    markListSourceChanged();
    show("plan.swap.done", "success");
  } else {
    show(swapped.errorKey, "error");
  }
}

// Lock (E5): a locked slot keeps its recipe when the plan is regenerated. The days of a batch lock together. The
// icon follows the tap at once; a refused save puts the previous plan back.
async function toggleLock(slot: MealPlanSlot) {
  const current = plan.value;
  if (!current || isSaving.value) {
    return;
  }

  const isLocked = !slot.isLocked;
  const slotIds = new Set(getBatchSlots(current.slots, recipes.value ?? [], slot).map((batchSlot) => batchSlot.id));
  const slots = current.slots.map((candidate) => (slotIds.has(candidate.id) ? { ...candidate, isLocked } : candidate));
  result.value = { status: "found", plan: { ...current, slots } };
  isSaving.value = true;
  const saved = await setSlotsLocked([...slotIds], isLocked);
  isSaving.value = false;

  if (!saved.isSaved) {
    result.value = { status: "found", plan: current };
    show(saved.errorKey, "error");
  }
}

// Generation (E4): fills the empty slots the plan shows; a recipe already chosen stays. Offered while any is empty.
// "Regenerate unlocked" (E5) replaces every generated recipe that is not locked; offered while there is one.
const visibleSlots = computed(() => {
  const mealTypes = getVisibleMealTypes(plan.value?.includeSnacks ?? true);
  return (plan.value?.slots ?? []).filter((slot) => mealTypes.includes(slot.mealType));
});
const hasEmptySlots = computed(() => visibleSlots.value.some((slot) => slot.recipeId === null));
const isPlanEmpty = computed(() => visibleSlots.value.every((slot) => slot.recipeId === null));
const canRegenerate = computed(
  () => !isReadOnly.value && visibleSlots.value.some((slot) => slot.recipeId !== null && !slot.isLocked),
);
const generatingMode = ref<GenerationMode | null>(null);

// Nutrition on request (F1): hidden until the user asks, then per meal, per day and on average for one participant
// at a time ("Showing for"), since a participant whose diet needs a protein swap eats the swap's macros.
watch(isNutritionShown, (isShown) => {
  if (isShown && !nutritionByRecipe.value) {
    loadNutrition();
  }
});

const nutritionParticipants = computed(() => {
  if (!plan.value) {
    return [];
  }
  if (plan.value.kind === "individual") {
    return profile.value ? [{ userId: profile.value.id, displayName: profile.value.displayName }] : [];
  }
  const ids = new Set(plan.value.participantIds);
  return members.value.filter((member) => ids.has(member.userId));
});
const chosenNutritionParticipantId = ref<string | null>(null);
// The chosen participant while they still eat from the plan; otherwise the viewer, or the first participant.
const nutritionParticipantId = computed({
  get: () => {
    const ids = nutritionParticipants.value.map((participant) => participant.userId);
    const chosen = chosenNutritionParticipantId.value;
    return chosen !== null && ids.includes(chosen) ? chosen : getDefaultNutritionParticipant(ids, viewerId.value);
  },
  set: (value: string | null) => {
    chosenNutritionParticipantId.value = value;
  },
});
const nutritionDiet = computed(() => {
  if (plan.value?.kind === "individual") {
    return profile.value?.diet ?? null;
  }
  return household.value?.members.find((member) => member.userId === nutritionParticipantId.value)?.diet ?? null;
});

// Swap estimates for the planned recipes and every participant's diet that can need a swap, read as one request
// whenever either changes.
const swapNutritionRequest = computed(() => {
  if (!isNutritionShown.value || !plan.value) {
    return null;
  }
  const recipeIds = [...new Set(visibleSlots.value.flatMap((slot) => (slot.recipeId ? [slot.recipeId] : [])))].sort();
  const diets = [...new Set((participantDiets.value ?? []).filter((diet) => diet !== "full"))].sort();
  return { recipeIds, diets, key: `${recipeIds.join(",")}|${diets.join(",")}` };
});
const { data: swapNutritionResult } = await useAsyncData(
  `plan-swap-nutrition-${id}`,
  () => {
    const request = swapNutritionRequest.value;
    return request
      ? loadSwapNutrition(request.recipeIds, request.diets)
      : Promise.resolve({ status: "loaded" as const, swapNutrition: {} });
  },
  { watch: [() => swapNutritionRequest.value?.key] },
);

const planNutrition = computed(() => {
  const current = plan.value;
  const nutritionById = nutritionByRecipe.value;
  if (!isNutritionShown.value || !current || !nutritionById || !recipes.value) {
    return null;
  }
  const nutritionRecipes = new Map(
    recipes.value.flatMap((recipe) => {
      const nutrition = nutritionById[recipe.id];
      return nutrition ? [[recipe.id, { mainProteins: recipe.mainProteins, nutrition }] as const] : [];
    }),
  );
  const swapNutrition = swapNutritionResult.value?.status === "loaded" ? swapNutritionResult.value.swapNutrition : {};
  return getPlanNutrition({
    slots: visibleSlots.value,
    dayCount: current.dayCount,
    recipes: nutritionRecipes,
    diet: nutritionDiet.value,
    swapNutrition: new Map(Object.entries(swapNutrition)),
  });
});
const isSwapNutritionFailed = computed(() => swapNutritionResult.value?.status === "failed");

// Adjusting by text (I3): the dialog has the AI turn the request into rules and the user confirm them; they are then
// applied like "Regenerate unlocked", so locked slots stay and nothing counts as skipped. Offered on a current or
// upcoming plan while any slot it shows is open to the generator.
const isAdjustOpen = ref(false);
const isAdjusting = ref(false);
const lockedSlotCount = computed(() => visibleSlots.value.filter((slot) => slot.isLocked && slot.recipeId !== null).length);
const canAdjust = computed(
  () =>
    Boolean(isAdjustmentAvailable.value) && !isReadOnly.value && lockedSlotCount.value < visibleSlots.value.length,
);

async function applyAdjustment(constraints: PlanConstraints) {
  const current = plan.value;
  if (!current || isSaving.value) {
    return;
  }

  isSaving.value = true;
  isAdjusting.value = true;
  const generated = await generate(current.id, "regenerate_unlocked", constraints);
  await refreshPlan();
  isAdjusting.value = false;
  isSaving.value = false;

  if (generated.isGenerated) {
    markListSourceChanged();
    isAdjustOpen.value = false;
    show(getAdjustmentDoneKey(generated.summary), "success");
  } else {
    show(generated.errorKey, "error");
  }
}

// Deleting is offered on a current or upcoming plan only: past plans are history (E6), which the cooldown reads.
const isDeleteOpen = ref(false);
const isDeleting = ref(false);

async function confirmDelete() {
  if (isSaving.value) {
    return;
  }

  isSaving.value = true;
  isDeleting.value = true;
  const deleted = await deletePlan(id);
  isDeleting.value = false;
  isSaving.value = false;
  isDeleteOpen.value = false;

  if (deleted.isDeleted) {
    show("plan.delete.done", "success");
    await navigateTo("/plans");
    return;
  }
  show(deleted.errorKey, "error");
  // Someone else may have deleted it first: the page shows what is there now.
  await refreshPlan();
}

async function generatePlan(mode: GenerationMode) {
  const current = plan.value;
  if (!current || isSaving.value) {
    return;
  }

  isSaving.value = true;
  generatingMode.value = mode;
  const generated = await generate(current.id, mode);
  // Also after "someone changed the plan meanwhile": the page shows what is there now.
  await refreshPlan();
  generatingMode.value = null;
  isSaving.value = false;

  if (generated.isGenerated) {
    markListSourceChanged();
    show(getGenerationDoneKey(generated.summary, mode), "success");
  } else {
    show(generated.errorKey, "error");
  }
}
</script>

<template>
  <LayoutPage width="full" is-compact>
    <LayoutBackButton to="/plans" :label="t('plan.detail.back')" data-testid="plan-back" />

    <!-- The plan, and from 1280px its shopping list beside it, as in the desktop design. -->
    <LayoutSplit v-if="plan" from="lg" phone-pane="main" is-aside-sticky :aside-label="t('shoppingList.title')">
      <header :class="$style.header">
        <div :class="$style.heading">
          <span :class="$style.kind" data-testid="plan-kind-label">{{ kindLabel }}</span>
          <h1 :class="$style.title">
            <span data-testid="plan-range">{{ range }}</span>
            <v-chip
              v-if="timeline"
              size="small"
              label
              variant="tonal"
              :color="timeline === 'past' ? undefined : 'primary'"
              :class="$style.status"
              data-testid="plan-status"
            >
              {{ t(`plan.status.${timeline}`) }}
            </v-chip>
          </h1>
        </div>
        <NutritionToggle is-compact-on-phone />
        <!-- A floating button above the navigation on phones, beside the title from 960px. -->
        <LayoutActionBar v-if="canRegenerate">
          <v-btn
            color="primary"
            size="large"
            rounded="pill"
            prepend-icon="mdi-auto-fix"
            :loading="generatingMode === 'regenerate_unlocked'"
            :disabled="isSaving"
            :class="$style.regenerate"
            data-testid="plan-regenerate"
            @click="generatePlan('regenerate_unlocked')"
          >
            {{ t("plan.regenerate.action") }}
          </v-btn>
        </LayoutActionBar>
      </header>

      <v-alert v-if="isReadOnly" type="info" variant="tonal" density="compact" data-testid="plan-past-notice">
        {{ t("plan.detail.pastNotice") }}
      </v-alert>

      <PlanAlongsideNotice v-if="alongside" :alongside="alongside" />

      <v-btn
        :to="`/plans/${plan.id}/list`"
        variant="tonal"
        color="primary"
        prepend-icon="mdi-cart-outline"
        append-icon="mdi-chevron-right"
        :class="$style.listLink"
        data-testid="plan-shopping-list"
      >
        {{ t("shoppingList.open") }}
      </v-btn>

      <PlanNutritionSummary
        v-if="isNutritionShown"
        v-model:participant-id="nutritionParticipantId"
        :nutrition="planNutrition"
        :participants="nutritionParticipants"
        :is-load-failed="nutritionFailed || recipesFailed"
        :is-swap-load-failed="isSwapNutritionFailed"
      />

      <div v-if="(hasEmptySlots && !isReadOnly) || canAdjust" :class="$style.generateActions">
        <v-btn
          v-if="hasEmptySlots && !isReadOnly"
          color="primary"
          size="large"
          prepend-icon="mdi-auto-fix"
          :loading="generatingMode === 'fill_empty'"
          :disabled="isSaving"
          :class="$style.generate"
          data-testid="plan-fill"
          @click="generatePlan('fill_empty')"
        >
          {{ isPlanEmpty ? t("plan.generate.action") : t("plan.generate.fillEmpty") }}
        </v-btn>
        <v-btn
          v-if="canAdjust"
          color="primary"
          variant="tonal"
          size="large"
          prepend-icon="mdi-creation"
          :disabled="isSaving"
          :class="$style.generate"
          data-testid="plan-adjust"
          @click="isAdjustOpen = true"
        >
          {{ t("plan.adjust.action") }}
        </v-btn>
      </div>

      <!-- A planning tip (X3) just above the week; the viewer can hide it. -->
      <TipPlanCard :plan-id="plan.id" :participant-count="plan.participantIds.length" />

      <div :class="$style.layout">
        <div :class="$style.settings">
          <!-- Individual plans have one participant, their owner, so they show no picker. -->
          <PlanParticipantPicker
            v-if="plan.kind === 'household' && household"
            v-model="participantIds"
            :members="household.members"
            :disabled="isSaving || isReadOnly"
          />
          <PlanSnackSettings
            v-model:include-snacks="includeSnacks"
            v-model:snacks-on-list="snacksOnList"
            :disabled="isSaving || isReadOnly"
          />
        </div>
        <!-- The day list on phones, the week grid from 960px (E6). -->
        <PlanDayList
          :plan="plan"
          :recipes="recipes"
          :hated="hated"
          :disabled="isSaving"
          :is-read-only="isReadOnly"
          :nutrition="planNutrition"
          :class="$style.dayList"
          @open="openSlot"
          @toggle-lock="toggleLock"
        />
        <PlanWeekGrid
          :plan="plan"
          :recipes="recipes"
          :hated="hated"
          :disabled="isSaving"
          :is-read-only="isReadOnly"
          :nutrition="planNutrition"
          :class="$style.weekGrid"
          @open="openSlot"
          @toggle-lock="toggleLock"
        />
      </div>

      <v-btn
        v-if="!isReadOnly"
        variant="text"
        color="error"
        size="large"
        prepend-icon="mdi-delete-outline"
        :disabled="isSaving"
        :class="$style.delete"
        data-testid="plan-delete"
        @click="isDeleteOpen = true"
      >
        {{ t("plan.delete.action") }}
      </v-btn>
      <LayoutConfirmDialog
        v-model="isDeleteOpen"
        icon="mdi-delete-outline"
        :title="t('plan.delete.title', { range })"
        :text="t(`plan.delete.text.${plan.kind}`)"
        :confirm-label="t('plan.delete.confirm')"
        :cancel-label="t('plan.delete.cancel')"
        :is-busy="isDeleting"
        @confirm="confirmDelete"
      />

      <PlanAdjustDialog
        v-if="canAdjust"
        v-model="isAdjustOpen"
        :plan-id="plan.id"
        :plan-days="planDays"
        :locked-count="lockedSlotCount"
        :is-applying="isAdjusting"
        @apply="applyAdjustment"
      />

      <PlanSlotPicker v-if="pickerSlot" v-model="isPickerOpen" :busy="isSaving" :is-narrow="slotView === 'recipe'">
        <PlanSlotRecipePanel
          v-if="slotView === 'recipe'"
          :recipe-id="pickerSlot.recipeId"
          :context="slotContext"
          :can-change="!isReadOnly"
          @change="showPicker"
          @close="isPickerOpen = false"
        />
        <PlanSlotPickerPanel
          v-else
          :target="pickerSlot"
          :slots="plan.slots"
          :plan-days="planDays"
          :context="slotContext"
          :recipes="recipes"
          :recipes-failed="recipesFailed"
          :hated="hated"
          :hated-failed="hatedFailed"
          :members="members"
          :viewer-id="viewerId"
          :enjoyed-recipe-ids="enjoyedRecipeIds"
          :participant-diets="participantDiets"
          :recent-recipes="recentRecipes"
          :disabled="isSaving"
          :is-swapping="isSwapping"
          :is-wide="isPickerWide"
          @choose="chooseRecipe"
          @clear="clearSlot"
          @swap="swapPickerSlot"
          @close="isPickerOpen = false"
          @retry="loadRecipes"
        />
      </PlanSlotPicker>

      <template #aside>
        <ShoppingListPanel v-if="isListBeside" :plan-id="plan.id" :source-version="listSourceVersion" is-pane />
      </template>
    </LayoutSplit>
    <v-alert v-else-if="result?.status === 'not-found'" type="warning" variant="tonal" data-testid="plan-not-found">
      {{ t("plan.errors.notFound") }}
    </v-alert>
    <v-alert v-else type="error" variant="tonal" data-testid="plan-load-failed">
      {{ t("plan.errors.loadFailed") }}
    </v-alert>
  </LayoutPage>
</template>

<style module>
.header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
}

.heading {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.regenerate {
  flex: 0 0 auto;
  text-transform: none;
}

.kind {
  font-size: 13px;
  font-weight: 600;
  color: var(--color-muted);
}

.title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  margin: 0;
  font-size: 24px;
  font-weight: 700;
}

.status {
  font-size: 12px;
  font-weight: 600;
}

.generateActions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.generate {
  text-transform: none;
}

.delete {
  align-self: flex-start;
  text-transform: none;
}

.listLink {
  align-self: flex-start;
  min-height: var(--touch-target);
  text-transform: none;
}

/* The week comes first, as in the week plan design; the plan's options follow it. */
.layout {
  display: flex;
  flex-direction: column-reverse;
  gap: var(--space-4);
}

.settings {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.weekGrid {
  display: none;
}

/* From 960px (md) the week becomes a grid, and the options sit side by side below it. */
@media (min-width: 960px) {
  .settings {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(320px, 1fr));
    align-items: start;
  }

  .dayList {
    display: none;
  }

  .weekGrid {
    display: flex;
  }
}

/* From 1280px (lg) the list is beside the plan, so the link to it goes. */
@media (min-width: 1280px) {
  .listLink {
    display: none;
  }
}
</style>
