package core

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
)

// digestAlgorithm names the comparison used for table data on both sides.
const digestAlgorithm = "sha256-copy-sorted"

// hashSorted hashes the set of row lines independent of order. Row order after
// a restore is not part of what a backup promises, so the comparison sorts.
func hashSorted(lines []string) string {
	cp := make([]string, len(lines))
	copy(cp, lines)
	sort.Strings(cp)
	h := sha256.New()
	for _, l := range cp {
		h.Write([]byte(l))
		h.Write([]byte("\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func countLines(s string) int64 {
	if s == "" {
		return 0
	}
	return int64(strings.Count(s, "\n") + 1)
}
