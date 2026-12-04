import type { ApiDataResponse } from "@zidicommerce/shared";

// Accept either an API origin or an explicit versioned/path-prefixed base.
const configuredBase = (import.meta.env.VITE_API_BASE_URL ?? "http://localhost:8080/v1").replace(/\/+$/, "");
const API_BASE_URL = /^https?:\/\/[^/?#]+$/.test(configuredBase) ? `${configuredBase}/v1` : configuredBase;

type JsonBody = Record<string, unknown> | Array<unknown>;

const TOKEN_KEY = "zidicommerce_token";
function isPublicPath(path: string) {
  return path === "/auth/google" || path === "/auth/providers" || path === "/auth/login" || path === "/auth/register" || path === "/auth/forgot-password" || path === "/auth/reset-password" || path.startsWith("/invitations/");
}

export const UNAUTHORIZED_EVENT = "zidicommerce:unauthorized";

export function getStoredToken() {
  return localStorage.getItem(TOKEN_KEY) ?? "";
}

export function setStoredToken(token: string) {
  localStorage.setItem(TOKEN_KEY, token.trim());
}

export function clearStoredToken() {
  localStorage.removeItem(TOKEN_KEY);
}

async function request<T>(method: string, path: string, body?: JsonBody | FormData): Promise<ApiDataResponse<T>> {
  const token = getStoredToken();
  const isForm = body instanceof FormData;
  // The browser sets the multipart boundary itself for FormData bodies.
  const headers: Record<string, string> = isForm ? {} : { "Content-Type": "application/json" };
  if (token && !isPublicPath(path)) {
    headers.Authorization = `Bearer ${token}`;
  }

  let response: Response;
  try {
    response = await fetch(`${API_BASE_URL}${path}`, {
      method,
      headers,
      body: isForm ? body : body ? JSON.stringify(body) : undefined,
    });
  } catch {
    throw new Error("Network error. Could not reach the API.");
  }

  if (!response.ok) {
    const payload = await response.json().catch(() => null);
    const serverMessage = String(payload?.error?.message ?? "").trim();
    const technical = /foreign key|constraint|sql|stack|panic|internal server|status \d{3}/i.test(serverMessage);
    const fallback: Record<number, string> = {
      400: "Please review the information and try again.",
      403: "You do not have permission to perform this action.",
      404: "This item is no longer available. Refresh the page to see the latest information.",
      409: "This item changed while you were working. Refresh the page and try again.",
      413: "This file is too large to upload.",
      429: "Too many requests were made. Wait a moment and try again.",
      503: path === "/auth/forgot-password" ? "Password recovery email is unavailable. Contact your workspace administrator." : "This service is temporarily unavailable. Please try again shortly.",
      500: "Something went wrong while completing this action. Try again.",
    };
    const message = serverMessage && !technical && response.status < 500 ? serverMessage : fallback[response.status] ?? "The request could not be completed. Try again.";
    if (response.status === 401 && !isPublicPath(path)) {
      clearStoredToken();
      window.dispatchEvent(new Event(UNAUTHORIZED_EVENT));
    }
    throw Object.assign(new Error(message), { status: response.status });
  }

  return response.json() as Promise<ApiDataResponse<T>>;
}

export function apiGet<T>(path: string) {
  return request<T>("GET", path);
}

export function apiPost<T>(path: string, body: JsonBody) {
  return request<T>("POST", path, body);
}

export function apiPatch<T>(path: string, body: JsonBody) {
  return request<T>("PATCH", path, body);
}

export function apiPut<T>(path: string, body: JsonBody) {
  return request<T>("PUT", path, body);
}

/** Sends a multipart form, for example a file upload. */
export function apiUpload<T>(path: string, form: FormData) {
  return request<T>("POST", path, form);
}

export function apiDelete<T>(path: string, body?: JsonBody) {
  return request<T>("DELETE", path, body);
}

export { API_BASE_URL };
