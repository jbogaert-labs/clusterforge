import createClient, { type Middleware } from "openapi-fetch";
import type { components, paths } from "./schema";
import { currentLang, tr } from "@/lib/tr";

export type Me = components["schemas"]["Me"];
export type User = components["schemas"]["User"];
export type ApiEvent = components["schemas"]["Event"];
export type ApiErrorBody = components["schemas"]["Error"];

// De CSRF-token komt uit de login-respons of /auth/me en gaat mee op elke
// request die iets wijzigt.
let csrfToken: string | null = null;

export function setCsrfToken(token: string | null) {
  csrfToken = token;
}

// getCsrfToken is voor een request buiten de client om, zoals de stroom van
// de assistent.
export function getCsrfToken() {
  return csrfToken;
}

// De taal gaat mee op elke request: de server vertaalt zijn eigen teksten
// (foutmeldingen, logboek, controles) naar die taal.
export const localeHeader = "X-CF-Locale";

const csrfMiddleware: Middleware = {
  onRequest({ request }) {
    request.headers.set(localeHeader, currentLang());
    if (csrfToken && !["GET", "HEAD", "OPTIONS"].includes(request.method)) {
      request.headers.set("X-CSRF-Token", csrfToken);
    }
    return request;
  },
};

// Opnieuw bevestigen via Authentik (OIDC). Een sessie via Authentik bevestigt
// een gevoelige wijziging door opnieuw aan te melden bij Authentik. Krijgt
// een wijziging oidc_reauth_required, dan vraagt reauthHandler (het venster
// uit ReauthDialog) dat te doen, en gaat dezelfde request daarna opnieuw.
type ReauthHandler = () => Promise<boolean>;
let reauthHandler: ReauthHandler | null = null;

export function setReauthHandler(h: ReauthHandler | null) {
  reauthHandler = h;
}

const pendingCopies = new WeakMap<Request, Request>();

const reauthMiddleware: Middleware = {
  onRequest({ request }) {
    if (!["GET", "HEAD", "OPTIONS"].includes(request.method)) pendingCopies.set(request, request.clone());
    return request;
  },
  async onResponse({ request, response }) {
    const copy = pendingCopies.get(request);
    pendingCopies.delete(request);
    if (response.status !== 403 || !copy || !reauthHandler) return response;
    let code: string | undefined;
    try {
      code = ((await response.clone().json()) as { code?: string })?.code;
    } catch {
      return response;
    }
    if (code !== "oidc_reauth_required") return response;
    if (!(await reauthHandler())) return response;
    return fetch(copy);
  },
};

// apiFetch is fetch voor helpers buiten de client om (eigen fetch met
// CSRF-header): met dezelfde herkansing na opnieuw bevestigen via Authentik.
// De body moet opnieuw te versturen zijn (een string).
export async function apiFetch(input: string, init?: RequestInit): Promise<Response> {
  const headers = new Headers(init?.headers);
  headers.set(localeHeader, currentLang());
  init = { ...init, headers };
  const method = (init?.method ?? "GET").toUpperCase();
  let res: Response;
  try {
    const timed = method === "GET" && !init?.signal && typeof AbortSignal.timeout === "function";
    res = await fetch(input, timed ? { ...init, signal: AbortSignal.timeout(GET_TIMEOUT_MS) } : init);
  } catch (e) {
    if (e instanceof DOMException && e.name === "TimeoutError") {
      throw new ApiError(504, "timeout", tr("l.api.client.geen_antwoord_van_de_server", { v: GET_TIMEOUT_MS / 1000 }));
    }
    throw e;
  }
  if (res.status !== 403 || !reauthHandler || ["GET", "HEAD", "OPTIONS"].includes(method)) return res;
  let code: string | undefined;
  try {
    code = ((await res.clone().json()) as { code?: string })?.code;
  } catch {
    return res;
  }
  if (code !== "oidc_reauth_required" || !(await reauthHandler())) return res;
  return fetch(input, init);
}

// Een GET die blijft hangen (een trage node, een volle verbindingspool in de
// browser) mag een kaart niet eeuwig op "Laden…" houden: na GET_TIMEOUT_MS
// breekt de client af en toont de kaart een fout (bug Mailrelay-pagina 8/12).
export const GET_TIMEOUT_MS = 45_000;

const timeoutMiddleware: Middleware = {
  onRequest({ request }) {
    if (request.method !== "GET" || typeof AbortSignal.timeout !== "function") return request;
    const t = AbortSignal.timeout(GET_TIMEOUT_MS);
    const signal = typeof AbortSignal.any === "function" ? AbortSignal.any([request.signal, t]) : t;
    return new Request(request, { signal });
  },
  onError({ error, request }) {
    if (error instanceof DOMException && error.name === "TimeoutError") {
      const path = new URL(request.url).pathname.replace(/^\/api\/v1/, "");
      return new ApiError(504, "timeout", tr("l.api.client.geen_antwoord_van_de_server_2", { v: GET_TIMEOUT_MS / 1000, path }));
    }
    if (error instanceof TypeError) return new ApiError(0, "network", tr("l.api.client.geen_verbinding_met_de_server"));
    return undefined;
  },
};

export const api = createClient<paths>({ baseUrl: "/api/v1", credentials: "same-origin" });
api.use(csrfMiddleware, reauthMiddleware, timeoutMiddleware);

export class ApiError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
    // field is het veld met de fout, zoals params.vip, als de server het noemt.
    public field?: string,
    // checks zijn de controles bij precheck_failed.
    public checks?: components["schemas"]["TestRunCheck"][],
    // diff is bij git_mismatch het verschil tussen Git en de export.
    public diff?: string,
  ) {
    super(message);
  }
}

// unwrap geeft de data terug of gooit een ApiError met de foutcode van de server.
export function unwrap<T>(res: { data?: T; error?: unknown; response: Response }): T {
  if (res.error !== undefined || !res.response.ok) {
    const body = res.error as Partial<ApiErrorBody> | undefined;
    throw new ApiError(
      res.response.status,
      body?.code ?? "unknown",
      body?.message ?? tr("common.onverwachte_fout", { status: res.response.status }),
      body?.field,
      body?.checks,
      body?.diff,
    );
  }
  return res.data as T;
}
