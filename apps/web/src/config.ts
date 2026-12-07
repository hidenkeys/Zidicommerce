/**
 * Website settings. Change the app URL or contact address through environment
 * variables at build time (see docs/website.md); nothing else needs editing.
 */
const appURL = (import.meta.env.PUBLIC_APP_URL || "https://zidicommerce-staging-admin-staging.up.railway.app").replace(/\/+$/, "");

export const APP_URL = appURL;
export const LOGIN_URL = `${appURL}/login`;
export const REGISTER_URL = `${appURL}/register`;

/** Deploys require this (Dockerfile.web fails without it); local builds fall back to the contact page. */
export const CONTACT_EMAIL = (import.meta.env.PUBLIC_CONTACT_EMAIL || "").trim();

export function contactHref(subject: string) {
  if (!CONTACT_EMAIL) return "/contact";
  return `mailto:${CONTACT_EMAIL}?subject=${encodeURIComponent(subject)}`;
}

export const SITE_NAME = "Zidi Commerce";
export const SITE_DESCRIPTION =
  "Sell on WhatsApp with an assistant that answers customers, takes orders and hands over to your team when it matters. Orders, catalogue, stock, payments and conversations in one workspace.";

/** The Zidi product family. Override the HQ address with PUBLIC_ZIDI_HQ_URL (e.g. on staging). */
export const ZIDI_HQ_URL = (import.meta.env.PUBLIC_ZIDI_HQ_URL || "https://zidihq.com").replace(/\/+$/, "");
export const ZIDI_CRM_URL = `${ZIDI_HQ_URL}/crm`;
export const ZIDI_SERVICES_WAITLIST = "mailto:info@zidihq.com?subject=Zidi%20Services%20waitlist";
