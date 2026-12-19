"use client";

import { useSearchParams } from "next/navigation";
import { useState } from "react";

// useUrlFilter bewaart een filter van een lijst in het adres (?cluster=…),
// zodat een link, de terugknop of een herlaadbeurt dezelfde lijst toont en
// je een gefilterde lijst kunt doorsturen. De waarde komt altijd uit het
// adres; een lege waarde haalt de parameter weg. history.replaceState voegt
// geen stap toe aan de geschiedenis. Met state null werkt Next useSearchParams
// bij; met de state van Next zelf denkt het dat het zijn eigen navigatie is.
//
// Next werkt useSearchParams pas iets later bij; daarom houdt de lijst de
// waarde ook zelf bij, zodat een vinkje of het zoekveld meteen reageert. Een
// ander adres (een link, de terugknop) wint altijd.
export function useUrlFilter(key: string): [string, (v: string) => void] {
  const fromUrl = useSearchParams().get(key) ?? "";
  const [state, setState] = useState({ value: fromUrl, url: fromUrl });
  let value = state.value;
  if (state.url !== fromUrl) {
    setState({ value: fromUrl, url: fromUrl });
    value = fromUrl;
  }
  const set = (v: string) => {
    setState((s) => ({ ...s, value: v }));
    const url = new URL(window.location.href);
    if (v) url.searchParams.set(key, v);
    else url.searchParams.delete(key);
    window.history.replaceState(null, "", url.pathname + url.search + url.hash);
  };
  return [value, set];
}
