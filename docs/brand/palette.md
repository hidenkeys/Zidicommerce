# ZidiCommerce palette v3

Applied in `packages/shared/src/zidi-tokens.css` (the source of truth). The palette follows zidihq.com: sunflower yellow `#FFC51A`, charcoal `#17191A` and white on an off-white `#F4F6F1` canvas, with deep green for section labels and success, and blue for focus, links and data. Violet is retired.

Rules:

- Yellow is a fill behind charcoal text (primary buttons, the active navigation pill, step markers). It is never text or an essential boundary on white.
- Charcoal carries the navigation sidebar, the setup hero and dark secondary actions.
- Blue `--z-focus` is the only focus and link colour. Selection uses the yellow tint `--z-selected`.
- Form fields use `--z-control-border` (3:1 boundary). Secondary buttons use `--z-button-outline` and yellow buttons use `--z-primary-edge`, so every button edge reaches 3:1 on white and canvas. `--z-button-border` is now a decorative divider only.

Ratios use WCAG sRGB relative luminance. AA normal text needs 4.5:1, large text and essential non-text boundaries need 3:1. Ratios below are calculated from the token values. Run `node scripts/check-contrast.mjs` (or `npm --workspace apps/admin run check:contrast`) whenever they change. The component test suite also enforces these checks.

## Semantic tokens

| Variable | Role | Light | Dark | Light / white | Dark / dark canvas |
|---|---|---|---|---|---|
| `--z-brand` | Brand fill (never text on white) | #FFC51A | #FFC51A | 1.58:1 | 11.67:1 |
| `--z-brand-strong` | Brand edge / selected row marker | #E0A800 | #FFD54A | 2.15:1 | 13.09:1 |
| `--z-brand-tint` | Brand tint surface | #FFF6D6 | #3A3115 | 1.08:1 | 1.44:1 |
| `--z-on-brand` | Text on brand | #17191A | #17191A | 17.64:1 | 1.05:1 |
| `--z-canvas` | App canvas | #F4F6F1 | #121414 | 1.09:1 | 1.00:1 |
| `--z-surface` | Cards and panels | #FFFFFF | #17191A | 1.00:1 | 1.05:1 |
| `--z-surface-subtle` | Table headers, subtle fills | #F8F9F6 | #202422 | 1.06:1 | 1.18:1 |
| `--z-ink` | Body text | #17191A | #F4F6F1 | 17.64:1 | 16.99:1 |
| `--z-muted` | Secondary text | #5B605C | #B8BDB9 | 6.42:1 | 9.70:1 |
| `--z-line` | Decorative divider | #E4E7E1 | #2F3431 | 1.25:1 | 1.46:1 |
| `--z-line-soft` | Row divider | #EEF0EB | #2A2E2C | 1.15:1 | 1.34:1 |
| `--z-control-border` | Form field boundary (3:1) | #8A8F8B | #7C827E | 3.29:1 | 4.71:1 |
| `--z-button-border` | Decorative divider (not a control edge) | #D5D9D2 | #3A3F3B | 1.43:1 | 1.72:1 |
| `--z-button-outline` | Secondary button edge (3:1) | #858A86 | #6B706C | 3.51:1 | 3.66:1 |
| `--z-primary` | Primary action fill | #FFC51A | #FFC51A | 1.58:1 | 11.67:1 |
| `--z-primary-hover` | Primary hover | #F5B800 | #FFD54A | 1.79:1 | 13.09:1 |
| `--z-on-primary` | Primary action text | #17191A | #17191A | 17.64:1 | 1.05:1 |
| `--z-primary-edge` | Primary button edge (3:1) | #A67C00 | #FFC51A | 3.82:1 | 11.67:1 |
| `--z-primary-strong` | Dark secondary action | #17191A | #F4F6F1 | 17.64:1 | 16.99:1 |
| `--z-on-primary-strong` | Text on dark action | #FFFFFF | #17191A | 1.00:1 | 1.05:1 |
| `--z-focus` | Focus ring, links, data | #3059D8 | #8EA9FF | 5.92:1 | 8.16:1 |
| `--z-link` | Link text | #3059D8 | #8EA9FF | 5.92:1 | 8.16:1 |
| `--z-selected` | Selected surface | #FFF6D6 | #3A3115 | 1.08:1 | 1.44:1 |
| `--z-accent-green` | Section eyebrows, assistant card | #10634C | #7FD1AE | 7.21:1 | 10.24:1 |
| `--z-danger` | Danger text | #9D2831 | #FFB5BC | 7.55:1 | 11.08:1 |
| `--z-danger-bg` | Danger surface | #FFF2F2 | #41262D | 1.09:1 | 1.36:1 |
| `--z-success` | Success text | #10634C | #88DAB0 | 7.21:1 | 11.18:1 |
| `--z-success-bg` | Success surface | #E8F4EE | #1C3329 | 1.13:1 | 1.37:1 |
| `--z-warning` | Warning text | #6B4E00 | #FFD970 | 7.74:1 | 13.57:1 |
| `--z-warning-bg` | Warning surface | #FFF6D6 | #3A3115 | 1.08:1 | 1.44:1 |
| `--z-info` | Info text | #3059D8 | #A9BEFF | 5.92:1 | 10.12:1 |
| `--z-info-bg` | Info surface | #EDF1FF | #222C4A | 1.13:1 | 1.34:1 |
| `--z-wa-wallpaper` | Preview wallpaper | #EAF0EB | #1B211F | 1.16:1 | 1.13:1 |
| `--z-wa-outgoing` | Preview outgoing | #FFE89A | #4A3F17 | 1.22:1 | 1.77:1 |
| `--z-wa-incoming` | Preview incoming | #FFFFFF | #2A302D | 1.00:1 | 1.37:1 |
| `--z-wa-tick` | Read receipt | #3059D8 | #8EA9FF | 5.92:1 | 8.16:1 |
| `--z-wa-header` | Preview header | #10634C | #173C32 | 7.21:1 | 1.52:1 |
| `--z-wa-on-header` | Preview header text | #FFFFFF | #F4F6F1 | 1.00:1 | 16.99:1 |
| `--z-wa-ink` | Preview message text | #17191A | #F4F6F1 | 17.64:1 | 16.99:1 |

## Sidebar (charcoal in both themes)

The dark sidebar uses a raised charcoal surface, distinct from the darker canvas. The active navigation pill stays sunflower yellow.

| Variable | Role | Light | Dark | Light / sidebar | Dark / sidebar |
|---|---|---|---|---|---|
| `--z-sidebar-bg` | Panel | #17191A | #1B1E1C | 1.00:1 | 1.00:1 |
| `--z-sidebar-card` | Raised card | #202422 | #252A27 | 1.12:1 | 1.15:1 |
| `--z-sidebar-line` | Divider | #2A2E2C | #2A2E2C | 1.28:1 | 1.22:1 |
| `--z-sidebar-track` | Progress track | #2F3431 | #2F3431 | 1.39:1 | 1.33:1 |
| `--z-sidebar-ink` | Navigation text | #C9CDC9 | #C9CDC9 | 10.97:1 | 10.46:1 |
| `--z-sidebar-muted` | Group labels, hints | #8E938F | #8E938F | 5.65:1 | 5.38:1 |
| `--z-sidebar-strong` | Active / hover text | #FFFFFF | #FFFFFF | 17.64:1 | 16.81:1 |

## Neutral scale

| Variable | Hex | On white | On #121414 |
|---|---|---|---|
| `--z-neutral-50` | #F8F9F6 | 1.06:1 | 17.50:1 |
| `--z-neutral-100` | #F1F2EF | 1.12:1 | 16.45:1 |
| `--z-neutral-200` | #E4E7E1 | 1.25:1 | 14.80:1 |
| `--z-neutral-300` | #D5D9D2 | 1.43:1 | 12.93:1 |
| `--z-neutral-400` | #A4A8A3 | 2.41:1 | 7.67:1 |
| `--z-neutral-500` | #737873 | 4.50:1 | 4.11:1 |
| `--z-neutral-600` | #5B605C | 6.42:1 | 2.88:1 |
| `--z-neutral-700` | #3A3F3B | 10.75:1 | 1.72:1 |
| `--z-neutral-800` | #202422 | 15.71:1 | 1.18:1 |
| `--z-neutral-900` | #17191A | 17.64:1 | 1.05:1 |
| `--z-neutral-950` | #121414 | 18.49:1 | 1.00:1 |

## Required pairing checks

These checks run in both the standalone contrast script and the Admin component suite. Values below are ratios; text minimum is 4.5:1 and essential control boundaries/focus minimum is 3:1.

| Pair | Light | Dark | Minimum |
|---|---|---|---|
| `ink / canvas` | 16.21:1 | 16.99:1 | 4.5:1 |
| `ink / surface` | 17.64:1 | 16.21:1 | 4.5:1 |
| `muted / surface` | 6.42:1 | 9.26:1 | 4.5:1 |
| `muted / canvas` | 5.90:1 | 9.70:1 | 4.5:1 |
| `on-primary / primary` | 11.13:1 | 11.13:1 | 4.5:1 |
| `on-primary / primary-hover` | 9.86:1 | 12.49:1 | 4.5:1 |
| `on-primary-strong / primary-strong` | 17.64:1 | 16.21:1 | 4.5:1 |
| `focus / surface` | 5.92:1 | 7.79:1 | 3:1 |
| `control-border / surface` | 3.29:1 | 4.50:1 | 3:1 |
| `control-border / canvas` | 3.02:1 | 4.71:1 | 3:1 |
| `button-outline / surface` | 3.51:1 | 3.49:1 | 3:1 |
| `button-outline / canvas` | 3.23:1 | 3.66:1 | 3:1 |
| `primary-edge / surface` | 3.82:1 | 11.13:1 | 3:1 |
| `primary-edge / canvas` | 3.51:1 | 11.67:1 | 3:1 |
| `success / success-bg` | 6.39:1 | 8.17:1 | 4.5:1 |
| `danger / danger-bg` | 6.92:1 | 8.17:1 | 4.5:1 |
| `warning / warning-bg` | 7.15:1 | 9.45:1 | 4.5:1 |
| `info / info-bg` | 5.25:1 | 7.53:1 | 4.5:1 |
| `link / surface` | 5.92:1 | 7.79:1 | 4.5:1 |
| `ink / selected` | 16.30:1 | 11.84:1 | 4.5:1 |
| `wa-ink / wa-outgoing` | 14.50:1 | 9.58:1 | 4.5:1 |
| `wa-ink / wa-incoming` | 17.64:1 | 12.38:1 | 4.5:1 |
| `wa-on-header / wa-header` | 7.21:1 | 11.16:1 | 4.5:1 |
| `sidebar-ink / sidebar-bg` | 10.97:1 | 10.46:1 | 4.5:1 |
| `sidebar-muted / sidebar-bg` | 5.65:1 | 5.38:1 | 4.5:1 |
| `sidebar-strong / sidebar-card` | 15.71:1 | 14.59:1 | 4.5:1 |

Status backgrounds are subtle fills, not boundaries: always pair them with their foreground colour and a text label. `--z-line` and `--z-line-soft` are deliberately below 3:1 and must not be the only boundary of an input.

The WhatsApp preview colours are simulation colours (yellow outgoing bubbles, a green header), not official WhatsApp brand specifications. Keep the visible "WhatsApp preview" label.

## Where the theme lives

- Tokens: `packages/shared/src/zidi-tokens.css` (both apps and the shared auth layout).
- Admin component layer: `apps/admin/src/styles/zidi-brand.css`, loaded after `global.css`. `global.css` holds no hard-coded hex; its legacy aliases (`--ink`, `--line`, `--accent`, …) resolve to these tokens.
- Auth screens: `packages/shared/src/access.css` and `apps/admin/src/components/auth-forms.css`.
- Field portals: `apps/field/src/styles.css` (brand layer at the end of the file).

## Rendering tokens

| Token | Light | Dark | Purpose |
|---|---|---|---|
| `--z-input-bg` | #FFFFFF | #17191A | Native form surface |
| `--z-overlay` | rgba(0,0,0,.48) | rgba(0,0,0,.68) | Modal and sheet backdrop |
| `--z-skeleton-base` | #E4E7E1 | #2F3431 | Loading placeholder |
| `--z-skeleton-highlight` | #F8F9F6 | #3A3F3B | Shimmer highlight |
| `--z-chart-1` | #3059D8 | #8EA9FF | Blue data series |
| `--z-chart-2` | #10634C | #88DAB0 | Green data series |
| `--z-chart-3` | #6B4E00 | #FFD970 | Amber data series |

`--z-shadow-card`, `--z-shadow-pop`, `--z-shadow-hover`, and `--z-shadow-inset` provide theme-specific elevation and control depth. Shadows supplement control borders; they never replace the required contrast boundary.

## Theme preference and motion

Admin offers System, Light and Dark in the account menu, plus a keyboard-accessible top-bar toggle. Preferences are stored per user as `zidi-theme:<user id>`; `zidi-theme:last` provides the pre-paint preference. System follows the operating system live. The HTML `dark` class, `data-theme`, and `color-scheme` always agree. Storage failures fall back to System.

Motion uses `--z-duration-instant` (80ms), `--z-duration-fast` (150ms), `--z-duration-base` (220ms), and `--z-duration-slow` (320ms). Easing tokens are `--z-ease-out`, `--z-ease-in-out`, and the sparingly used `--z-ease-spring`. Data transitions use opacity and transform; reduced motion disables entrance motion, stagger, and count-up. Theme colours transition only during an explicit theme change.
