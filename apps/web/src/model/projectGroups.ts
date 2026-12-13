interface ProjectActivity<T> {
  project: T;
  id: string;
  lastActivityAt: number;
  hasUnfinishedTasks: boolean;
  hasNeeds: boolean;
  hasUnread: boolean;
  keeperWorking: boolean;
}

/** One computer's project rows, newest first in each section (layout 13.1). */
export function splitProjects<T>(entries: readonly ProjectActivity<T>[]): { projects: T[]; quietProjects: T[] } {
  const projects: T[] = [];
  const quietProjects: T[] = [];
  const ordered = [...entries].sort(
    (a, b) => b.lastActivityAt - a.lastActivityAt || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0),
  );
  for (const entry of ordered) {
    const active = entry.hasUnfinishedTasks || entry.hasNeeds || entry.hasUnread || entry.keeperWorking;
    (active ? projects : quietProjects).push(entry.project);
  }
  return { projects, quietProjects };
}
