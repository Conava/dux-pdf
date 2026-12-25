package doc

import (
	"strconv"
	"strings"
)

// An empty text means all pages.
func ParseRange(text string, count int) ([]int, error) {
	if strings.TrimSpace(text) == "" {
		text = "1-" + strconv.Itoa(count)
	}
	var indexes []int
	for part := range strings.SplitSeq(text, ",") {
		from, to, isSpan := strings.Cut(part, "-")
		first, err := parsePageNumber(from, count)
		if err != nil {
			return nil, err
		}
		last := first
		if isSpan {
			if last, err = parsePageNumber(to, count); err != nil {
				return nil, err
			}
		}
		if last < first {
			return nil, newError(CodeInvalid, "page range %q runs backwards", strings.TrimSpace(part))
		}
		if len(indexes)+last-first+1 > maxPages {
			return nil, newError(CodeTooMany, "page range has more than %d pages", maxPages)
		}
		for number := first; number <= last; number++ {
			indexes = append(indexes, number-1)
		}
	}
	return indexes, nil
}

func parsePageNumber(text string, count int) (int, error) {
	number, err := strconv.ParseUint(strings.TrimSpace(text), 10, 31)
	if err != nil || number < 1 || number > uint64(count) {
		return 0, newError(CodeInvalid, "%q is not a page from 1 to %d", strings.TrimSpace(text), count)
	}
	return int(number), nil
}
