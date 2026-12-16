import { getCurrentInstance, onUnmounted, toValue, watchEffect } from "vue";
import type { MaybeRefOrGetter } from "vue";

interface MetaTag {
  name: string;
  content: string;
}

interface HeadInput {
  title?: MaybeRefOrGetter<string | null | undefined>;
  meta?: MetaTag[];
}

const HTML_ESCAPES: Record<string, string> = { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" };
const HTML_SPECIAL_CHARACTER_REGEX = /[&<>"']/g;

// Nuxt's useHead, for what the pages set: the document title and <meta> tags, while the page is shown. Inertia owns
// <head> (it removes a <title> it did not add), so they go through its head manager, as its <Head> component's do.
export function useHead({ title, meta = [] }: HeadInput): void {
  const provider = getCurrentInstance()?.proxy?.$headManager.createProvider();
  if (!provider) {
    return;
  }

  const metaElements = meta.map(
    ({ name, content }) => `<meta data-inertia="${escapeHtml(name)}" name="${escapeHtml(name)}" content="${escapeHtml(content)}">`,
  );
  watchEffect(() => {
    const value = toValue(title);
    const titleElements = value ? [`<title data-inertia="">${escapeHtml(value)}</title>`] : [];
    provider.update([...titleElements, ...metaElements]);
  });
  onUnmounted(() => provider.disconnect());
}

function escapeHtml(text: string): string {
  return text.replace(HTML_SPECIAL_CHARACTER_REGEX, (character) => HTML_ESCAPES[character] ?? character);
}
