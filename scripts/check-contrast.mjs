import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { resolve } from 'node:path';

export const tokenPath = fileURLToPath(new URL('../packages/shared/src/zidi-tokens.css', import.meta.url));
export function parseThemes(css) {
  const clean = css.replace(/\/\*[\s\S]*?\*\//g, '');
  const block = (selector) => {
    const body = clean.match(new RegExp(`${selector}\\s*\\{([^}]+)\\}`))?.[1];
    if (!body) throw new Error(`Missing theme block ${selector}`);
    return Object.fromEntries([...body.matchAll(/(--z-[\w-]+)\s*:\s*([^;]+);/g)].map(([, key, value]) => [key, value.trim()]));
  };
  const light = block(':root');
  return { light, dark: { ...light, ...block('\\.dark') } };
}
export function resolveColor(tokens, key, seen = new Set()) {
  if (seen.has(key)) throw new Error(`Circular token ${key}`);
  seen.add(key);
  const value = tokens[key];
  if (!value) throw new Error(`Missing color token ${key}`);
  const alias = value.match(/^var\((--z-[\w-]+)\)$/);
  if (alias) return resolveColor(tokens, alias[1], seen);
  if (!/^#[\da-f]{6}$/i.test(value)) throw new Error(`Expected opaque hex color for ${key}: ${value}`);
  return value;
}
export function contrast(a, b) {
  const luminance = (hex) => {
    const channels = hex.slice(1).match(/../g).map((part) => parseInt(part, 16) / 255).map((n) => n <= .04045 ? n / 12.92 : ((n + .055) / 1.055) ** 2.4);
    return channels[0] * .2126 + channels[1] * .7152 + channels[2] * .0722;
  };
  const x = luminance(a), y = luminance(b);
  return (Math.max(x, y) + .05) / (Math.min(x, y) + .05);
}
export const pairs = [
  ['ink', 'canvas', 4.5], ['ink', 'surface', 4.5], ['muted', 'surface', 4.5], ['muted', 'canvas', 4.5],
  ['on-primary', 'primary', 4.5], ['on-primary', 'primary-hover', 4.5], ['on-primary-strong', 'primary-strong', 4.5],
  ['focus', 'surface', 3], ['control-border', 'surface', 3], ['control-border', 'canvas', 3],
  ['button-outline', 'surface', 3], ['button-outline', 'canvas', 3], ['primary-edge', 'surface', 3], ['primary-edge', 'canvas', 3],
  ['success', 'success-bg', 4.5], ['danger', 'danger-bg', 4.5], ['warning', 'warning-bg', 4.5], ['info', 'info-bg', 4.5],
  ['link', 'surface', 4.5], ['ink', 'selected', 4.5],
  ['wa-ink', 'wa-outgoing', 4.5], ['wa-ink', 'wa-incoming', 4.5], ['wa-on-header', 'wa-header', 4.5],
  ['sidebar-ink', 'sidebar-bg', 4.5], ['sidebar-muted', 'sidebar-bg', 4.5], ['sidebar-strong', 'sidebar-card', 4.5],
];
export function checkContrast(css = readFileSync(tokenPath, 'utf8')) {
  const themes = parseThemes(css);
  return pairs.map(([fg, bg, minimum]) => {
    const row = { pair: `${fg} / ${bg}`, minimum };
    for (const theme of ['light', 'dark']) row[theme] = contrast(resolveColor(themes[theme], `--z-${fg}`), resolveColor(themes[theme], `--z-${bg}`));
    return row;
  });
}
export function assertContrast(rows) {
  const failures = rows.flatMap((row) => ['light', 'dark'].filter((theme) => row[theme] < row.minimum).map((theme) => `${theme} ${row.pair}: ${row[theme].toFixed(2)} < ${row.minimum}`));
  if (failures.length) throw new Error(`Contrast failures:\n${failures.join('\n')}`);
}
if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const rows = checkContrast();
    console.table(rows.map((r) => ({ Pair: r.pair, Light: r.light.toFixed(2), Dark: r.dark.toFixed(2), Minimum: r.minimum })));
    assertContrast(rows);
    console.log(`PASS: ${rows.length} pairs in both themes (${rows.length * 2} assertions).`);
  } catch (error) { console.error(error.message); process.exitCode = 1; }
}
