import en from "../internal/localization/en.json";

// In Bun unit tests, English translations are available synchronously.
// Vite's slimLocalizationPlugin replaces this module with a dynamic import so
// Chinese-locale startups never load or parse the English catalog.
export const initialEnCatalog: Record<string, string> = en;
export const loadEnCatalog = async (): Promise<Record<string, string>> => en;
