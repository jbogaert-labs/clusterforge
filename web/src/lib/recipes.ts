"use client";

import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { api, unwrap } from "./api/client";
import type { components } from "./api/schema";
import { tr } from "@/lib/tr";

export type RecipeSummary = components["schemas"]["RecipeSummary"];
export type RecipeVersion = components["schemas"]["RecipeVersion"];
export type RecipeVersionDetail = components["schemas"]["RecipeVersionDetail"];
export type RecipeCheck = components["schemas"]["RecipeCheck"];
export type RecipeParsed = components["schemas"]["RecipeParsed"];
export type RecipeExample = components["schemas"]["RecipeExample"];
export type RecipeStep = RecipeParsed["roles"][number]["steps"][number];

export function useRecipes() {
  return useQuery({ queryKey: ["recipes"], queryFn: async () => unwrap(await api.GET("/recipes")) });
}

export function useRecipeExamples() {
  return useQuery({
    queryKey: ["recipes", "examples"],
    queryFn: async () => unwrap(await api.GET("/recipes/examples")),
    staleTime: Infinity,
  });
}

export function useRecipeVersion(name: string | null, version: string | null) {
  return useQuery({
    queryKey: ["recipes", name, version],
    enabled: !!name && !!version,
    queryFn: async () =>
      unwrap(
        await api.GET("/recipes/{recipeName}/versions/{recipeVersion}", {
          params: { path: { recipeName: name!, recipeVersion: version! } },
        }),
      ),
  });
}

// useRecipeCheck controleert de tekst een halve seconde nadat je stopt met
// typen.
export function useRecipeCheck(source: string) {
  const [debounced, setDebounced] = useState(source);
  useEffect(() => {
    const t = setTimeout(() => setDebounced(source), 500);
    return () => clearTimeout(t);
  }, [source]);
  return useQuery({
    queryKey: ["recipes", "check", debounced],
    enabled: debounced.trim() !== "",
    placeholderData: keepPreviousData,
    queryFn: async () => unwrap(await api.POST("/recipes/check", { body: { source: debounced } })),
  });
}

export function useSaveRecipe() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (source: string) => unwrap(await api.POST("/recipes", { body: { source } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["recipes"] }),
  });
}

export function useDeleteRecipeVersion() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ name, version }: { name: string; version: string }) =>
      unwrap(
        await api.DELETE("/recipes/{recipeName}/versions/{recipeVersion}", {
          params: { path: { recipeName: name, recipeVersion: version } },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["recipes"] }),
  });
}

export const stepKinds: Record<string, string> = {
  package: tr("common.pakketten"),
  file: tr("common.bestand_2"),
  ini_set: tr("l.recipes.instelling"),
  service: tr("common.dienst"),
  user: tr("common.gebruiker"),
  directory: tr("common.map"),
  command: tr("common.commando"),
  repo_deb: tr("common.repository"),
  repo: tr("common.repository"),
  db_database: tr("common.database"),
  db_user: tr("l.recipes.databasegebruiker"),
  db_import: tr("l.recipes.schema_laden"),
};

export function needLabel(n: RecipeParsed["needs"][number]) {
  if (n.service === "vip") return "VIP";
  if (n.service === "database") return n.engine === "postgresql" ? tr("l.recipes.postgresql_patroni") : tr("l.recipes.mariadb_galera");
  return n.service;
}

export const healthLabel = (h: RecipeParsed["roles"][number]["health"][number]) => {
  switch (h.kind) {
    case "service":
      return tr("l.recipes.dienst_draait", { target: h.target });
    case "http":
      return tr("l.recipes.geeft", { target: h.target, expect: h.expect });
    case "port":
      return tr("l.recipes.poort_luistert", { v: h.target });
    case "db":
      return tr("l.recipes.de_database_mag_schrijven");
  }
  return h.kind;
};

export type Composition = components["schemas"]["Composition"];
export type Blueprint = components["schemas"]["Blueprint"];

export function useBlueprints() {
  return useQuery({ queryKey: ["blueprints"], queryFn: async () => unwrap(await api.GET("/blueprints")) });
}

export function useComposeBlueprint() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: Composition) => unwrap(await api.POST("/blueprints", { body })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["blueprints"] });
      void qc.invalidateQueries({ queryKey: ["templates"] });
    },
  });
}
