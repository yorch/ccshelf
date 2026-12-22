package cache

// WriteDir is WriteDirChecked without the modesIgnored result, for the tests.
func WriteDir(dir, prefix, file string, content []byte) (string, error) {
	p, _, err := WriteDirChecked(dir, prefix, file, content)
	return p, err
}
