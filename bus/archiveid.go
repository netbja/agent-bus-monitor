package bus

// ArchiveIDKey is {p}:archive-id, which the dispatchers before
// project-lifecycle write at every pass with whatever id the archive on
// their disk holds. No reader takes it, and nothing here writes it: a
// project is named by ProjectIDKey. It stays known, so that a delete and a
// backup name it and it revives no project.
func ArchiveIDKey(project string) string { return project + ":archive-id" }
