import type { NuxtLink, NuxtPage, RouterLink } from "./links";

// The link components app.ts registers globally.
declare module "vue" {
  interface GlobalComponents {
    NuxtLink: typeof NuxtLink;
    NuxtPage: typeof NuxtPage;
    RouterLink: typeof RouterLink;
  }
}

export {};
