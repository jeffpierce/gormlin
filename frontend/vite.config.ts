import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  plugins: [react()], build: { minify: process.env.SHELL_DAY_NAMES ? false : 'esbuild' },
});
