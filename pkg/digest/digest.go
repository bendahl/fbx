package digest

import (
	"crypto/md5"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"hash"
	"strings"
)

func Parse(value string) (hash.Hash, string, error) {
	algorithm, encoded, _ := strings.Cut(value, ":")
	algorithm = strings.ToLower(algorithm)
	var h hash.Hash
	switch algorithm {
	case "sha256":
		h = sha256.New()
	case "sha512":
		h = sha512.New()
	case "md5":
		h = md5.New()
	default:
		return nil, "", fmt.Errorf("digest must use sha256:, sha512:, or md5:")
	}
	raw, err := hex.DecodeString(encoded)
	if err != nil || len(raw) != h.Size() {
		return nil, "", fmt.Errorf("%s digest must contain %d hexadecimal digits", algorithm, 2*h.Size())
	}
	return h, algorithm + ":" + hex.EncodeToString(raw), nil
}
