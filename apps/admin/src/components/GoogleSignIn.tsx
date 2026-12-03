import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { apiGet, apiPost, setStoredToken } from "../api/client";
import type { AuthUser } from "../auth";
import { readTheme, resolveTheme } from "../lib/theme";
import "./google-sign-in.css";

type GoogleID = {
  initialize(options: { client_id: string; callback: (response: { credential: string }) => void; ux_mode: "popup"; auto_select: false }): void;
  renderButton(element: HTMLElement, options: { theme: "outline" | "filled_black"; text: "continue_with" | "signin_with"; size: "large"; width: number }): void;
};
declare global { interface Window { google?: { accounts: { id: GoogleID } } } }
let providers: Promise<{ google: { enabled: boolean; client_id: string } }> | undefined;
let script: Promise<void> | undefined;
function loadGoogle() {
  if (window.google?.accounts.id) return Promise.resolve();
  return script ??= new Promise<void>((resolve, reject) => {
    const src = "https://accounts.google.com/gsi/client";
    const existing = document.querySelector<HTMLScriptElement>(`script[src="${src}"]`);
    const element = existing ?? document.createElement("script");
    element.addEventListener("load", () => resolve(), { once: true });
    element.addEventListener("error", () => reject(new Error("Google unavailable")), { once: true });
    if (!existing) { element.src = src; element.async = true; document.head.appendChild(element); }
  });
}

export function GoogleSignIn({ mode, nextPath }: { mode: "login" | "register"; nextPath: string }) {
  const navigate = useNavigate();
  const button = useRef<HTMLDivElement>(null);
  const busy = useRef(false);
  const [clientID, setClientID] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    let cancelled = false;
    providers ??= apiGet<{ google: { enabled: boolean; client_id: string } }>("/auth/providers").then(response => response.data);
    void providers.then(async ({ google }) => {
      if (!google.enabled || !google.client_id) return;
      await loadGoogle();
      if (!cancelled && window.google?.accounts.id) setClientID(google.client_id);
    }).catch(() => { /* Optional provider stays hidden if unavailable. */ });
    return () => { cancelled = true; };
  }, []);
  useEffect(() => {
    const id = window.google?.accounts.id;
    const element = button.current;
    if (!clientID || !id || !element) return;
    let cancelled = false;
    id.initialize({ client_id: clientID, ux_mode: "popup", auto_select: false, callback: response => {
      if (cancelled || busy.current) return;
      busy.current = true;
      setError("");
      void apiPost<{ access_token: string; created: boolean; user: AuthUser }>("/auth/google", { credential: response.credential }).then(({ data }) => {
        if (cancelled) return;
        setStoredToken(data.access_token);
        const org = data.user.organization_id;
        navigate(data.created || !org || org === "00000000-0000-0000-0000-000000000000" ? "/setup" : nextPath, { replace: true });
      }).catch(err => { if (!cancelled) setError(err instanceof Error ? err.message : "Request failed"); }).finally(() => { busy.current = false; });
    } });
    let lastKey = "";
    const render = () => {
      const root = document.documentElement;
      const theme = root.dataset.theme ?? resolveTheme(readTheme(localStorage), window.matchMedia("(prefers-color-scheme: dark)").matches);
      const width = Math.max(200, Math.min(400, Math.floor(element.getBoundingClientRect().width)));
      // Only re-render when width or theme changes; the button's own height change must not loop.
      const key = `${theme}:${width}`;
      if (key === lastKey) return;
      lastKey = key;
      element.replaceChildren();
      id.renderButton(element, { theme: theme === "dark" ? "filled_black" : "outline", text: mode === "register" ? "continue_with" : "signin_with", size: "large", width });
    };
    render();
    const themeObserver = new MutationObserver(render);
    themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
    const resize = new ResizeObserver(render);
    resize.observe(element);
    return () => { cancelled = true; themeObserver.disconnect(); resize.disconnect(); element.replaceChildren(); };
  }, [clientID, mode, navigate, nextPath]);
  if (!clientID) return null;
  return <div className="z-google-sign-in"><div className="z-google-sign-in__divider"><span>or</span></div><div ref={button} />{error && <p role="alert" className="error-text">{error}</p>}</div>;
}
