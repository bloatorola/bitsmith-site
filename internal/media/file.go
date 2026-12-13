package media

import "os"

func defaultWriteFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0o644)
}

func defaultRename(oldpath, newpath string) error {
	return os.Rename(oldpath, newpath)
}

func defaultRemove(path string) error {
	return os.Remove(path)
}
