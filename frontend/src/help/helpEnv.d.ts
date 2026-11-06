// The manual's Markdown is bundled at build time with Vite's import.meta.glob.
// This repo's tsconfig does not pull in vite/client, so the one signature the
// Help view uses is declared here instead of widening every file's types.
interface ImportMeta {
  glob(
    pattern: string,
    options: { readonly query: '?raw'; readonly import: 'default'; readonly eager: true },
  ): Record<string, string>;
}
