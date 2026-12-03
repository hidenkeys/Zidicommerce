export type ThemePreference = "system" | "light" | "dark";
type Storage = Pick<globalThis.Storage, "getItem" | "setItem">;
export function validTheme(value: unknown): ThemePreference {
  return value === "light" || value === "dark" ? value : "system";
}
export function readTheme(storage: Storage, userId?: string): ThemePreference {
  try { return validTheme(storage.getItem(userId ? `zidi-theme:${userId}` : "zidi-theme:last")); } catch { return "system"; }
}
export function persistTheme(storage: Storage, userId: string, preference: ThemePreference) {
  try { storage.setItem(`zidi-theme:${userId}`, preference); storage.setItem("zidi-theme:last", preference); } catch { /* Private browsing may block storage. */ }
}
export function resolveTheme(preference: ThemePreference, systemDark: boolean): "light" | "dark" {
  return preference === "system" ? (systemDark ? "dark" : "light") : preference;
}
export function applyTheme(root: Pick<HTMLElement, "classList" | "dataset" | "style">, theme: "light" | "dark") {
  root.classList.toggle("dark", theme === "dark");
  root.dataset.theme = theme;
  root.style.colorScheme = theme;
}
