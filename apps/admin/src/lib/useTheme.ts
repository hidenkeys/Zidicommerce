import { useLayoutEffect, useState } from "react";
import { applyTheme, persistTheme, readTheme, resolveTheme, type ThemePreference } from "./theme";

export function useTheme(userId: string) {
  const [preference, setPreference] = useState<ThemePreference>(() => { try { return readTheme(window.localStorage, userId); } catch { return "system"; } });
  const [systemDark, setSystemDark] = useState(() => window.matchMedia("(prefers-color-scheme: dark)").matches);
  useLayoutEffect(() => {
    let next: ThemePreference = "system";
    try { next = readTheme(window.localStorage, userId); persistTheme(window.localStorage, userId, next); } catch { /* Storage unavailable. */ }
    setPreference(next);
  }, [userId]);
  useLayoutEffect(() => {
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    const update = () => setSystemDark(media.matches);
    update(); media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, []);
  const theme = resolveTheme(preference, systemDark);
  useLayoutEffect(() => {
    const root = document.documentElement;
    root.dataset.themePreference = preference;
    const changed = root.dataset.theme !== theme;
    if (changed) root.classList.add("z-theme-switching");
    applyTheme(root, theme);
    const timer = window.setTimeout(() => root.classList.remove("z-theme-switching"), 200);
    return () => { window.clearTimeout(timer); root.classList.remove("z-theme-switching"); };
  }, [theme, preference]);
  function choose(next: ThemePreference) {
    try { persistTheme(window.localStorage, userId, next); } catch { /* Storage unavailable. */ }
    setPreference(next);
  }
  return { preference, theme, choose };
}
