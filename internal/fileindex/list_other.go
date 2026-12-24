//go:build !darwin

package fileindex

func list(abs string) (listing, error) {
	return listPortable(abs)
}
