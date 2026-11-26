/**
 * Which of the ten project colours a project gets (docs/layout.md section
 * 5): the name trimmed and lower-cased, FNV-1a (32 bit) over its UTF-8
 * bytes, modulo 10. iOS and Android compute the same, so a project has
 * one colour everywhere.
 */
export function projectColorIndex(name: string): number {
  const bytes = new TextEncoder().encode(name.trim().toLowerCase());
  let hash = 0x811c9dc5;
  for (const byte of bytes) {
    hash ^= byte;
    hash = Math.imul(hash, 0x01000193) >>> 0;
  }
  return hash % 10;
}
