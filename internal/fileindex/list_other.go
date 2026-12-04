//go:build !darwin

package fileindex

func list(abs string) ([]item, error) {
	return listPortable(abs)
}
