package pathid

// SameVolume reports whether two folders, links followed, are on one file
// system. Between two a file cannot be moved, only copied.
func SameVolume(one, other string) (bool, error) {
	first, err := volumeOf(one)
	if err != nil {
		return false, err
	}
	second, err := volumeOf(other)
	return first == second, err
}
