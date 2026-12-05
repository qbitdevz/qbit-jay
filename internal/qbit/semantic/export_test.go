package semantic

// SetRename replaces the rename used by Install's swap and returns a restore.
func SetRename(f func(oldpath, newpath string) error) func() {
	old := renameFile
	renameFile = f
	return func() { renameFile = old }
}
