package runtimeenv

import "github.com/YukiagoTpf/bonfire/internal/folders"

func (s *rtSession) folder() folders.Session {
	at := s.lastActivityAt
	if at.IsZero() {
		at = s.updatedAt
	}
	return folders.Session{Dir: s.cwd, Agent: string(s.ref.Agent), UsedAt: at.UnixMilli(),
		Running: s.runner != nil && !s.sleeping && !s.closed && !s.importing && !s.faulted}
}

func (e *Env) folderSources() ([]folders.Session, []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	sessions := make([]folders.Session, 0, len(e.sessions)+len(e.recentFolders))
	for _, s := range e.sessions {
		sessions = append(sessions, s.folder())
	}
	for dir, at := range e.recentFolders {
		sessions = append(sessions, folders.Session{Dir: dir, UsedAt: at})
	}
	return sessions, nil
}

// Runtime discards ended session records after replay. Keep just their
// most recently used directories for this daemon's lifetime.
func (e *Env) rememberFolderLocked(s *rtSession) {
	f := s.folder()
	if f.Dir == "" || e.recentFolders[f.Dir] >= f.UsedAt {
		return
	}
	if e.recentFolders == nil {
		e.recentFolders = make(map[string]int64)
	}
	e.recentFolders[f.Dir] = f.UsedAt
	if len(e.recentFolders) > 512 {
		oldest := f.Dir
		for dir, at := range e.recentFolders {
			if at < e.recentFolders[oldest] {
				oldest = dir
			}
		}
		delete(e.recentFolders, oldest)
	}
}
