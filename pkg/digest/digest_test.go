package digest_test

import (
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"fbx/pkg/digest"
)

// These public checksums are for the literal messages "abc" and "".
var algorithms = []struct {
	name       string
	digits     int
	abc, empty string
}{
	{
		name: "sha256", digits: 64,
		abc:   "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
		empty: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
	},
	{
		name: "sha512", digits: 128,
		abc:   "ddaf35a193617abacc417349ae20413112e6fa4e89a97ea20a9eeee64b55d39a2192992a274fc1a836ba3c23a3feebbd454d4423643ce80e2a9ac94fa54ca49f",
		empty: "cf83e1357eefb8bdf1542850d66d8007d620e4050b5715dc83f4a921d36ce9ce47d0d13c5d85f2b0ff8318d2877eec2f63b931bd47417a81a538327af927da3e",
	},
	{
		name: "md5", digits: 32,
		abc:   "900150983cd24fb0d6963f7d28e17f72",
		empty: "d41d8cd98f00b204e9800998ecf8427e",
	},
}

func TestParseSupportedAlgorithms(t *testing.T) {
	for _, tc := range algorithms {
		t.Run(tc.name, func(t *testing.T) {
			// The expected digest need not match a payload until the caller hashes it.
			value := tc.name + ":" + strings.Repeat("0", tc.digits)
			h, normalized, err := digest.Parse(value)
			if err != nil {
				t.Fatal(err)
			}
			if h == nil {
				t.Fatal("Parse returned a nil hasher on success")
			}
			if normalized != value {
				t.Errorf("normalized = %q, want %q", normalized, value)
			}
			if _, err := h.Write([]byte("abc")); err != nil {
				t.Fatal(err)
			}
			if got := hex.EncodeToString(h.Sum(nil)); got != tc.abc {
				t.Errorf("checksum of abc = %q, want %q", got, tc.abc)
			}
		})
	}
}

func TestParseNormalizesCase(t *testing.T) {
	for _, tc := range []struct {
		algorithm string
		digits    int
	}{
		{"ShA256", 64},
		{"sHa512", 128},
		{"Md5", 32},
	} {
		t.Run(tc.algorithm, func(t *testing.T) {
			encoded := "00aBcDeF" + strings.Repeat("12", (tc.digits-8)/2)
			value := tc.algorithm + ":" + encoded
			_, normalized, err := digest.Parse(value)
			if err != nil {
				t.Fatal(err)
			}
			if want := strings.ToLower(value); normalized != want {
				t.Errorf("normalized = %q, want %q", normalized, want)
			}
		})
	}
}

func TestParseRejectsInvalidInput(t *testing.T) {
	validHex := strings.Repeat("ab", 32)
	algorithmHints := []string{"sha256:", "sha512:", "md5:"}
	sha256Hints := []string{"sha256", "64", "hexadecimal"}
	type testCase struct {
		name, value string
		hints       []string
	}
	cases := []testCase{
		{"empty input", "", algorithmHints},
		{"empty algorithm", ":" + validHex, algorithmHints},
		{"unsupported algorithm", "sha1:" + validHex, algorithmHints},
		{"bare hexadecimal", validHex, algorithmHints},
		{"missing separator", "sha256", sha256Hints},
		{"empty digest", "sha256:", sha256Hints},
		{"odd digit count", "sha256:" + validHex[:63], sha256Hints},
		{"non hexadecimal at correct length", "sha256:" + validHex[:63] + "g", sha256Hints},
		{"additional separator", "sha256:" + validHex + ":00", sha256Hints},
		{"leading algorithm whitespace", " sha256:" + validHex, algorithmHints},
		{"trailing algorithm whitespace", "sha256 :" + validHex, algorithmHints},
		{"leading digest whitespace", "sha256: " + validHex, sha256Hints},
		{"trailing digest whitespace", "sha256:" + validHex + " ", sha256Hints},
	}
	for _, algorithm := range algorithms {
		hints := []string{algorithm.name, fmt.Sprint(algorithm.digits), "hexadecimal"}
		cases = append(cases,
			testCase{algorithm.name + " one byte short", algorithm.name + ":" + strings.Repeat("ab", algorithm.digits/2-1), hints},
			testCase{algorithm.name + " one byte long", algorithm.name + ":" + strings.Repeat("ab", algorithm.digits/2+1), hints},
		)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, normalized, err := digest.Parse(tc.value)
			if err == nil {
				t.Fatal("Parse accepted invalid input")
			}
			if h != nil {
				t.Error("Parse returned a hasher on failure")
			}
			if normalized != "" {
				t.Errorf("normalized = %q on failure, want empty string", normalized)
			}
			for _, hint := range tc.hints {
				if !strings.Contains(err.Error(), hint) {
					t.Errorf("error %q lacks guidance %q", err, hint)
				}
			}
		})
	}
}

func TestParseReturnsIndependentHashers(t *testing.T) {
	for _, tc := range algorithms {
		t.Run(tc.name, func(t *testing.T) {
			value := tc.name + ":" + strings.Repeat("0", tc.digits)
			first, _, err := digest.Parse(value)
			if err != nil {
				t.Fatal(err)
			}
			second, _, err := digest.Parse(value)
			if err != nil {
				t.Fatal(err)
			}
			if first == nil || second == nil {
				t.Fatal("Parse returned a nil hasher on success")
			}
			if _, err := first.Write([]byte("abc")); err != nil {
				t.Fatal(err)
			}
			if got := hex.EncodeToString(second.Sum(nil)); got != tc.empty {
				t.Errorf("second hasher checksum = %q, want empty-input checksum %q", got, tc.empty)
			}
		})
	}
}
