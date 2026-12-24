// returnPath is de pagina om na het inloggen naar terug te keren: alleen een
// pad binnen ClusterForge, nooit een ander adres. De browser leest het adres
// eerst zelf (een tab of regeleinde valt weg, \ telt als /, .. wordt
// opgeruimd); pas op wat dan overblijft, telt de controle.
export function returnPath(search: string, origin: string = window.location.origin): string {
  const t = new URLSearchParams(search).get("terug") ?? "";
  if (!t.startsWith("/")) return "/";
  let u: URL;
  try {
    u = new URL(t, origin);
  } catch {
    return "/";
  }
  // Een pad met // vooraan is voor de router weer een ander adres.
  if (u.origin !== origin || /^\/(\/|login|api\/)/.test(u.pathname)) return "/";
  return u.pathname + u.search + u.hash;
}
