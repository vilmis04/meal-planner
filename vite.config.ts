import { fileURLToPath } from "node:url";
import vue from "@vitejs/plugin-vue";
import laravel from "laravel-vite-plugin";
import AutoImport from "unplugin-auto-import/vite";
import Components from "unplugin-vue-components/vite";
import { defineConfig } from "vite";
import vuetify from "vite-plugin-vuetify";

const sourceDirectory = fileURLToPath(new URL("./resources/js", import.meta.url));
const sharedDirectory = fileURLToPath(new URL("./shared", import.meta.url));

// Components, composables and utils are used without imports, as they were under Nuxt, so they kept their code.
export default defineConfig({
  resolve: {
    alias: {
      "~": sourceDirectory,
      "#shared": sharedDirectory,
    },
  },
  plugins: [
    laravel({
      input: ["resources/js/app.ts"],
      refresh: false,
    }),
    vue(),
    vuetify({ autoImport: true }),
    AutoImport({
      imports: [
        "vue",
        {
          "~/compat/route": ["useRoute", "useRouter", "navigateTo"],
          "~/compat/state": ["useState", "callOnce", "useAsyncData"],
          "~/compat/head": ["useHead"],
          "~/compat/fetch": ["$fetch"],
          "~/compat/i18n": ["useI18n"],
        },
      ],
      dirs: ["resources/js/composables", "resources/js/utils", "shared/utils"],
      dts: "resources/js/auto-imports.d.ts",
      vueTemplate: true,
    }),
    Components({
      dirs: ["resources/js/components"],
      // components/auth/AuthSignInForm.vue is <AuthSignInForm>, as Nuxt named it.
      directoryAsNamespace: true,
      collapseSamePrefixes: true,
      dts: "resources/js/components.d.ts",
    }),
  ],
  server: {
    host: "localhost",
  },
});
