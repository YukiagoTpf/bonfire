export type ThemeChoice = "light" | "dark" | "system";

/**
 * Sets <html data-theme>: the tokens (src/styles/tokens.css) switch on it.
 * "system" follows the OS and keeps following it.
 */
export function applyTheme(choice: ThemeChoice): () => void {
  const media = window.matchMedia("(prefers-color-scheme: dark)");
  const set = () => {
    const dark = choice === "dark" || (choice === "system" && media.matches);
    document.documentElement.dataset.theme = dark ? "dark" : "light";
  };
  set();
  if (choice !== "system") return () => {};
  media.addEventListener("change", set);
  return () => media.removeEventListener("change", set);
}
