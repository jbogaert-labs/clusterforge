"use client";

import { MutationCache, QueryCache, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useState, useSyncExternalStore, type ReactNode } from "react";
import { ApiError } from "@/lib/api/client";
import { meQueryKey } from "@/lib/auth";
import { ReauthDialog } from "@/components/auth/ReauthDialog";
import { useApplyBranding } from "@/lib/branding";

// BrandingSync keeps the house style on the page, on the sign-in page too.
function BrandingSync() {
  useApplyBranding();
  return null;
}

const noSubscribe = () => () => {};

// useHydrated is false tijdens het bouwen en het hydrateren, daarna true.
// De statische HTML wordt in het Engels gebouwd; wie Nederlands gebruikt,
// kreeg daardoor eerst Engelse tekst en een hydratiefout (React #418) op
// elke pagina. Nu tekent de pagina pas in de browser, in de juiste taal.
function useHydrated() {
  return useSyncExternalStore(
    noSubscribe,
    () => true,
    () => false,
  );
}

export function Providers({ children }: { children: ReactNode }) {
  const hydrated = useHydrated();
  const [client] = useState(() => {
    // Een 401 midden in het werk betekent dat de sessie verlopen of beëindigd
    // is: dan meteen naar de loginpagina, in plaats van foutmeldingen op elke
    // kaart.
    const onError = (err: unknown) => {
      if (err instanceof ApiError && err.status === 401 && err.code === "unauthenticated" && c.getQueryData(meQueryKey)) {
        c.setQueryData(meQueryKey, null);
      }
    };
    const c: QueryClient = new QueryClient({
        queryCache: new QueryCache({ onError }),
        mutationCache: new MutationCache({ onError }),
        defaultOptions: {
          queries: {
            retry: (count, err) => !(err instanceof ApiError && (err.status < 500 || err.code === "timeout")) && count < 2,
            refetchOnWindowFocus: true,
          },
        },
      });
    return c;
  });
  return (
    <QueryClientProvider client={client}>
      {hydrated && (
        <>
          <BrandingSync />
          {children}
          <ReauthDialog />
        </>
      )}
    </QueryClientProvider>
  );
}
