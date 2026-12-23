"use client";

import { useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";

// useLiveUpdates luistert naar /api/v1/stream en laadt na elke wijziging de
// lijsten, details en het logboek opnieuw. Valt de stream weg, dan verbindt de
// browser zelf opnieuw; de schermen verversen intussen ook op een timer.
//
// A tab in the background closes its stream after a while and opens it again
// when it is shown. Over plain HTTP a browser has only six connections per
// server for all tabs together, and an open stream keeps one: with six tabs
// open, the next page would never load.
const HIDDEN_CLOSE_MS = 5_000;

export function useLiveUpdates(enabled: boolean) {
  const qc = useQueryClient();
  useEffect(() => {
    if (!enabled || typeof EventSource === "undefined") return;
    let es: EventSource | undefined;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const onChange = () => {
      // Een reeks wijzigingen tegelijk geeft één keer opnieuw laden.
      clearTimeout(timer);
      timer = setTimeout(() => {
        void qc.invalidateQueries({ queryKey: ["clusters"] });
        void qc.invalidateQueries({ queryKey: ["nodes"] });
        void qc.invalidateQueries({ queryKey: ["events"] });
        void qc.invalidateQueries({ queryKey: ["audit"] });
        void qc.invalidateQueries({ queryKey: ["jobs"] });
        void qc.invalidateQueries({ queryKey: ["proxmox"] });
        void qc.invalidateQueries({ queryKey: ["backups"] });
        void qc.invalidateQueries({ queryKey: ["test-runs"] });
        void qc.invalidateQueries({ queryKey: ["deps"] });
        void qc.invalidateQueries({ queryKey: ["gitops"] });
        void qc.invalidateQueries({ queryKey: ["incidents"] });
        void qc.invalidateQueries({ queryKey: ["risk"] });
        void qc.invalidateQueries({ queryKey: ["map"] });
        void qc.invalidateQueries({ queryKey: ["docs"] });
        void qc.invalidateQueries({ queryKey: ["updates"] });
        void qc.invalidateQueries({ queryKey: ["commands"] });
      }, 300);
    };
    const open = () => {
      if (es) return;
      es = new EventSource("/api/v1/stream");
      es.addEventListener("change", onChange);
    };
    const close = () => {
      es?.close();
      es = undefined;
    };
    let closing: ReturnType<typeof setTimeout> | undefined;
    const onVisibility = () => {
      clearTimeout(closing);
      if (document.hidden) {
        closing = setTimeout(close, HIDDEN_CLOSE_MS);
      } else if (!es) {
        open();
        // What changed while the stream was closed.
        onChange();
      }
    };
    if (document.hidden) onVisibility();
    else open();
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      clearTimeout(timer);
      clearTimeout(closing);
      document.removeEventListener("visibilitychange", onVisibility);
      close();
    };
  }, [enabled, qc]);
}
