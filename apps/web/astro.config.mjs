import { defineConfig } from "astro/config";
import sitemap from "@astrojs/sitemap";

// The public site URL is used for canonical links, Open Graph tags and the sitemap.
const site = process.env.PUBLIC_SITE_URL || "https://zidicommerce.up.railway.app";

export default defineConfig({
  site,
  output: "static",
  trailingSlash: "never",
  build: { format: "file" },
  integrations: [sitemap({ filter: (page) => !page.endsWith("/404") })],
});
