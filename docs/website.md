# Zidi Commerce website

The public marketing site lives in `apps/web`. It is an Astro static site with no client framework; the only script is the mobile menu.

| | URL |
| --- | --- |
| Website | https://zidicommerce.up.railway.app |
| App (merchant admin) | https://zidicommerce-staging-admin-staging.up.railway.app |

The site makes no API calls. "Log in" and "Get started" link to the app's `/login` and `/register` routes.

## Pages

`/`, `/features`, `/pricing`, `/contact`, `/privacy`, `/terms`, and a custom 404. Privacy and Terms are plain-language drafts and carry a "Draft — pending legal review" banner (`src/components/LegalNotice.astro`); remove it once legal has approved the final text.

Content rules: describe only what the product does today, and don't add pricing figures, customer logos or testimonials without real sources.

## Configuration

Set at build time (all in `src/config.ts`):

| Variable | Purpose | Default |
| --- | --- | --- |
| `PUBLIC_APP_URL` | Where Log in / Get started point | staging admin URL |
| `PUBLIC_CONTACT_EMAIL` | Address for demo, sales and contact mailto links | none; **required** by `Dockerfile.web` |
| `PUBLIC_SITE_URL` | Canonical URLs, Open Graph and sitemap | `https://zidicommerce.up.railway.app` |

If you change `PUBLIC_SITE_URL`, also update the sitemap line in `apps/web/public/robots.txt`.

## Local development

```bash
npm install
npm run dev:web          # http://localhost:4321
npm run check:web        # astro check + production build
```

## Deploy (Railway)

Service `zidicommerce-web` in project `zidicommerce-staging`, environment `staging`. It builds from `Dockerfile.web` and serves `apps/web/dist` with nginx (`deploy/web-nginx.conf`) on port 8080, with `/health` for health checks.

Deploy from a clean export of the merged commit, never from a working tree:

```bash
git archive --format=tar <commit> | tar -x -C <empty-dir>
cd <empty-dir>
railway link --project zidicommerce-staging --environment staging --service zidicommerce-web
railway up --service zidicommerce-web --environment staging --ci
```

Service variables: `RAILWAY_DOCKERFILE_PATH=Dockerfile.web`, `PUBLIC_APP_URL`, `PUBLIC_CONTACT_EMAIL`, `PUBLIC_SITE_URL`.
