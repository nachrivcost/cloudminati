import { defineConfig } from 'astro/config';

export default defineConfig({
  site: 'https://cloudminati.com',
  trailingSlash: 'always',
  build: { format: 'directory', inlineStylesheets: 'never' },
  markdown: {
    shikiConfig: { theme: 'github-dark-default', wrap: false },
  },
});
