package release

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var versionFormat = regexp.MustCompile(`^(0|[1-9]\d{0,8})\.(0|[1-9]\d{0,8})\.(0|[1-9]\d{0,8})(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$`)

// CompareVersions orders two versions as Semantic Versioning does.
func CompareVersions(a, b string) (int, error) {
	left, right := versionFormat.FindStringSubmatch(a), versionFormat.FindStringSubmatch(b)
	if left == nil || right == nil {
		return 0, fmt.Errorf("cannot compare versions %q and %q", a, b)
	}
	for i := 1; i <= 3; i++ {
		if order := compareNumbers(left[i], right[i]); order != 0 {
			return order, nil
		}
	}
	return comparePreRelease(left[4], right[4]), nil
}

func comparePreRelease(a, b string) int {
	// A pre-release comes before the release itself.
	if a == "" || b == "" {
		return cmp.Compare(len(b), len(a))
	}
	left, right := strings.Split(a, "."), strings.Split(b, ".")
	for i := range min(len(left), len(right)) {
		if order := compareIdentifiers(left[i], right[i]); order != 0 {
			return order
		}
	}
	return cmp.Compare(len(left), len(right))
}

func compareIdentifiers(a, b string) int {
	_, errA := strconv.ParseUint(a, 10, 64)
	_, errB := strconv.ParseUint(b, 10, 64)
	switch {
	case errA == nil && errB == nil:
		return compareNumbers(a, b)
	case errA == nil:
		return -1
	case errB == nil:
		return 1
	}
	return strings.Compare(a, b)
}

func compareNumbers(a, b string) int {
	x, _ := strconv.ParseUint(a, 10, 64)
	y, _ := strconv.ParseUint(b, 10, 64)
	return cmp.Compare(x, y)
}
