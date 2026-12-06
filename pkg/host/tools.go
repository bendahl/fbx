package host

import (
	"fmt"
	"os"
	"path/filepath"
)

// Tool resolves system tools without using the environment's PATH when running as root.
func Tool(name string) (string, error) {
	for _, dir := range []string{"/usr/sbin", "/usr/bin", "/sbin", "/bin"} {
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
			return path, nil
		}
	}
	return "", fmt.Errorf("%s is required in a system binary directory", name)
}
