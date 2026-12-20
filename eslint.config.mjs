// @ts-check
import js from "@eslint/js";
import pluginVue from "eslint-plugin-vue";
import globals from "globals";
import tseslint from "typescript-eslint";

// Vuetify props that are shown to the user, on top of the HTML attributes vue/no-bare-strings-in-template checks.
const TRANSLATED_ATTRIBUTES = [
  "title",
  "subtitle",
  "text",
  "label",
  "hint",
  "placeholder",
  "prefix",
  "suffix",
  "messages",
  "error-messages",
  "no-data-text",
  "loading-text",
  "close-text",
  "alt",
  "aria-label",
  "aria-placeholder",
  "aria-roledescription",
  "aria-valuetext",
  "aria-description",
];

// Numbers, dates and lists are formatted through shared/utils/localeFormat.ts only (X1).
const LOCALE_FORMAT_RESTRICTIONS = [
  {
    selector:
      "NewExpression[callee.object.name='Intl'][callee.property.name=/^(NumberFormat|DateTimeFormat|ListFormat|PluralRules|RelativeTimeFormat|DisplayNames)$/]",
    message: "Format through shared/utils/localeFormat.ts, so every screen reads the same in each language.",
  },
  {
    selector: "CallExpression[callee.property.name=/^toLocale(String|DateString|TimeString)$/]",
    message: "Format through shared/utils/localeFormat.ts, so every screen reads the same in each language.",
  },
];

export default tseslint.config(
  {
    // Built assets, generated declarations and Go's own files.
    ignores: ["public/build/**", "resources/js/auto-imports.d.ts", "resources/js/components.d.ts", "storage/**", "coverage/**"],
  },
  js.configs.recommended,
  ...tseslint.configs.recommended,
  ...pluginVue.configs["flat/recommended"],
  {
    files: ["**/*.vue"],
    languageOptions: { parserOptions: { parser: tseslint.parser } },
  },
  {
    languageOptions: { globals: { ...globals.browser, ...globals.node } },
  },
  {
    // Components, composables and utils are auto-imported (vite.config.ts); TypeScript checks those names instead.
    files: ["**/*.ts", "**/*.vue"],
    rules: { "no-undef": "off" },
  },
  {
    rules: {
      // Nuxt's names: pages are "index.vue", and components keep the names they had.
      "vue/multi-word-component-names": "off",
      // Template layout is left to the author, as under @nuxt/eslint (formatting off).
      "vue/max-attributes-per-line": "off",
      "vue/html-indent": "off",
      "vue/singleline-html-element-content-newline": "off",
      "vue/multiline-html-element-content-newline": "off",
      // A leading underscore marks a value left unused on purpose.
      "@typescript-eslint/no-unused-vars": ["error", { argsIgnorePattern: "^_", varsIgnorePattern: "^_" }],
      "vue/block-order": ["error", { order: ["script", "template", "style"] }],
      // All UI text comes from i18n/locales (X1): text and user-facing props in templates must be translation keys.
      "vue/no-bare-strings-in-template": [
        "error",
        { attributes: { "/.+/": TRANSLATED_ATTRIBUTES }, directives: ["v-text"] },
      ],
      "no-restricted-syntax": ["error", ...LOCALE_FORMAT_RESTRICTIONS],
    },
  },
  {
    // The stand-ins for Nuxt's and vue-router's components are small render functions kept together.
    files: ["resources/js/compat/**/*.ts"],
    rules: { "vue/one-component-per-file": "off" },
  },
  {
    files: ["shared/utils/localeFormat.ts", "i18n/pluralRules.ts"],
    rules: { "no-restricted-syntax": "off" },
  },
  {
    // The service worker (X5) runs in the worker's scope, not a page's.
    files: ["public/sw.js"],
    languageOptions: { globals: { ...globals.serviceworker } },
  },
);
