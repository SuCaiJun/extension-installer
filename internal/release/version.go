package release

import (
	"fmt"
	"strconv"
	"strings"
)

type Version [4]uint64

func ParseVersion(text string) (Version, error) {
	var out Version
	parts := strings.Split(strings.TrimSpace(text), ".")
	if len(parts) == 0 || len(parts) > 4 {
		return out, fmt.Errorf("扩展版本格式无效：%q", text)
	}
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '+') {
			return out, fmt.Errorf("扩展版本格式无效：%q", text)
		}
		n, err := strconv.ParseUint(part, 10, 16)
		if err != nil {
			return out, fmt.Errorf("扩展版本格式无效：%q", text)
		}
		out[i] = n
	}
	return out, nil
}

func CompareVersions(a, b string) (int, error) {
	left, err := ParseVersion(a)
	if err != nil {
		return 0, err
	}
	right, err := ParseVersion(b)
	if err != nil {
		return 0, err
	}
	for i := range left {
		if left[i] < right[i] {
			return -1, nil
		}
		if left[i] > right[i] {
			return 1, nil
		}
	}
	return 0, nil
}
