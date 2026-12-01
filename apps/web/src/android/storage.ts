import type { Place } from "@/screens/main/parts";

export class AndroidSpaceStore {
  private readonly scrolls = new Map<string, Map<string, number>>();

  private prefix(id: string) { return `bonfire.android.${encodeURIComponent(id)}:`; }

  private read(key: string) {
    try { return localStorage.getItem(key); } catch { return null; }
  }

  private write(key: string, value: string) {
    try {
      if (value) localStorage.setItem(key, value);
      else localStorage.removeItem(key);
    } catch { /* Storage is optional. */ }
  }

  getDraft(id: string, key: string) { return this.read(`${this.prefix(id)}draft.${key}`) ?? ""; }
  setDraft(id: string, key: string, value: string) { this.write(`${this.prefix(id)}draft.${key}`, value); }

  getScroll(id: string, key: string) { return this.scrolls.get(id)?.get(key); }
  setScroll(id: string, key: string, value: number) {
    const scrolls = this.scrolls.get(id) ?? new Map<string, number>();
    scrolls.set(key, value);
    this.scrolls.set(id, scrolls);
  }

  getPlace(id: string): Place | undefined {
    try { return JSON.parse(this.read(`${this.prefix(id)}place`) ?? "null") ?? undefined; } catch { return; }
  }
  setPlace(id: string, place: Place) { this.write(`${this.prefix(id)}place`, JSON.stringify(place)); }

  clear(id: string) {
    this.scrolls.delete(id);
    try {
      const prefix = this.prefix(id);
      for (let i = localStorage.length - 1; i >= 0; i--) {
        const key = localStorage.key(i);
        if (key?.startsWith(prefix)) localStorage.removeItem(key);
      }
      localStorage.removeItem(`bonfire.pinnedProjects.v1.${id}`);
    } catch { /* Storage is optional. */ }
  }
}
