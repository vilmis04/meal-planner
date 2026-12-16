import type { Diet, Protein } from "./diet";
import type { SWAP_LOCALES } from "./proteinSwap";

export type SwapLocale = (typeof SWAP_LOCALES)[number];

export interface SwapNutrition {
  caloriesKcal: number | null;
  carbohydrates: number | null;
  protein: number | null;
  fat: number | null;
}

// A swap's text in one language (X1c): its note, and each replacement's item.
export interface SwapNoteText {
  locale: string;
  note: string | null;
}

export interface SwapItemText {
  locale: string;
  item: string;
}

/*
 * What the API returns for a ready swap: each replaced ingredient next to its original. note and item are the
 * Lithuanian source; notes and texts hold every language the swap is stored in, so the page picks the viewer's
 * (localizeSwap() in shared/utils/recipeSwap.ts) and follows a switch of language without asking again.
 */
export interface ProteinSwapView {
  recipeId: string;
  diet: Diet;
  locale: SwapLocale;
  note: string | null;
  notes: SwapNoteText[];
  nutrition: SwapNutrition | null;
  nutritionApproximate: true;
  generatedAt: string;
  items: {
    position: number;
    original: { item: string; amount: number | null; unit: string | null };
    item: string;
    texts: SwapItemText[];
    amount: number | null;
    unit: string | null;
    replacementProtein: Protein;
  }[];
}
