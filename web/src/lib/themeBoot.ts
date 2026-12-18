// themeBootScript zet het gekozen thema vóór de eerste weergave, zodat de
// pagina niet eerst licht en dan donker flitst. Los van theme.ts omdat de
// root-layout geen client-module mag importeren voor een gewone string.
export const themeKey = "cf-theme";

// Ook de taal van deze browser (cf-locale, zie tr.ts) komt meteen op
// <html lang>, voor schermlezers.
export const themeBootScript = `try{var t=localStorage.getItem("${themeKey}");if(t==="light"||t==="dark")document.documentElement.setAttribute("data-theme",t);var l=localStorage.getItem("cf-locale");if(l==="nl"||l==="en")document.documentElement.lang=l}catch(e){}`;
