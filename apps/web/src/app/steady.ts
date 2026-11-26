// Lists that do not jump (ui-guidelines 7.10). Pure; tests in steady.test.ts.

/**
 * A row keeps the place it first had: rows still there stay in the order
 * they were shown, new ones go after them in the order they came.
 */
export function steadyOrder(shown: readonly string[], present: readonly string[]): string[] {
  const here = new Set(present);
  const kept = shown.filter((key) => here.has(key));
  const seen = new Set(kept);
  return [...kept, ...present.filter((key) => !seen.has(key))];
}
