// themeBootScript zet het gekozen thema vóór de eerste weergave, zodat de
// pagina niet eerst licht en dan donker flitst. Los van theme.ts omdat de
// root-layout geen client-module mag importeren voor een gewone string.
export const themeKey = "cf-theme";

// The house style (accent colour, background) as last seen in this browser,
// set again before the first paint; lib/branding.ts keeps it up to date.
export const brandKey = "cf-brand";

// Ook de taal van deze browser (cf-locale, zie tr.ts) komt meteen op
// <html lang>, voor schermlezers.
export const themeBootScript = `try{var t=localStorage.getItem("${themeKey}");if(t==="light"||t==="dark")document.documentElement.setAttribute("data-theme",t);var l=localStorage.getItem("cf-locale");if(l==="nl"||l==="en")document.documentElement.lang=l;var b=JSON.parse(localStorage.getItem("${brandKey}")||"null");if(b&&typeof b.css==="string"){var st=document.createElement("style");st.id="cf-brand";st.textContent=b.css;document.head.appendChild(st);if(b.brand)document.documentElement.setAttribute("data-brand","");if(b.bg)document.documentElement.setAttribute("data-bg","")}}catch(e){}`;
