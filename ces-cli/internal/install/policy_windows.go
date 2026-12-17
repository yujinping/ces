//go:build windows

package install

func currentUID() uint32 {
	return 0
}

func fileOwnerUID(path string) (uint32, error) {
	return 0, nil
}
