/*
 * Protein swaps (D2) as the pages read them. The rules for generating them, checking the AI's answers and
 * translating them live in Go (swaps/rules.go, swaps/translation.go), which `./app swaps:generate` runs.
 */
import type { SwapLocale } from "./proteinSwap.types";

// Swaps are generated in the recipe content language (Lithuanian) and translated once into the others (X1c).
export const SWAP_LOCALES = ["lt", "en"] as const;
export const DEFAULT_SWAP_LOCALE: SwapLocale = "lt";
