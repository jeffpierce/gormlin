import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  plugins: [react()], ...((globalThis as any).process?.env?.SHELL_DAY_NAMES ? { esbuild: { minifyIdentifiers: false, minifySyntax: true, minifyWhitespace: true } } : {}),
});
