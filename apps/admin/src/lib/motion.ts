/** Pure motion policy shared by the hooks and node tests. */
export function staggerDelay(index: number, reduced = false) {
  return reduced ? 0 : Math.min(Math.max(index, 0), 8) * 30;
}

export function countUpValue(value: number, progress: number, reduced = false) {
  if (reduced || progress >= 1) return value;
  return value * (1 - Math.pow(1 - Math.max(0, progress), 3));
}

export function formatCount(value: number, currency?: string, locale = "en-NG") {
  return new Intl.NumberFormat(locale, currency ? { style: "currency", currency, maximumFractionDigits: 0 } : { maximumFractionDigits: 0 }).format(value);
}
