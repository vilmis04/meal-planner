import "~/assets/css/tokens.css";
import "~/assets/css/theme.css";
import "~/assets/css/touch.css";
import { createInertiaApp } from "@inertiajs/vue3";
import { createApp, h } from "vue";
import { i18n } from "~/compat/i18n";
import { NuxtLink, NuxtPage, RouterLink } from "~/compat/links";
import { createPageResolver } from "~/compat/pages";
import type { PageModule } from "~/compat/pages";
import { setupHouseholdReset } from "~/plugins/household";
import { setupProfileSync } from "~/plugins/profile";
import { setupPwa } from "~/plugins/pwa";
import { vuetify } from "~/plugins/vuetify";

void createInertiaApp({
  resolve: createPageResolver(import.meta.glob<PageModule>("./pages/**/*.vue")),
  progress: { color: "rgb(var(--v-theme-primary))" },
  async setup({ el, App, props, plugin }) {
    if (!el) {
      return;
    }

    const app = createApp({ render: () => h(App, props) })
      .use(plugin)
      .use(vuetify)
      .use(i18n)
      .component("NuxtLink", NuxtLink)
      .component("NuxtPage", NuxtPage)
      .component("RouterLink", RouterLink);

    syncRootColorScheme();
    setupHouseholdReset();
    setupPwa(props.initialPage.props);
    // The profile's language and theme apply before the first paint, so the page never flips after it.
    await setupProfileSync(readSessionUser(props.initialPage.props)?.id);

    app.mount(el);
  },
});
