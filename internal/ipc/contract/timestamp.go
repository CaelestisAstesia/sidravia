package contract

import (
	"regexp"
	"time"
)

var timestampPattern = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?(?:Z|[+-]\d\d:\d\d)$`)

func validTimestamp(text string) bool {
	if !timestampPattern.MatchString(text) {
		return false
	}
	observed, err := time.Parse(time.RFC3339Nano, text)
	if err != nil || observed.IsZero() {
		return false
	}
	if text[len(text)-1] != 'Z' {
		offset := text[len(text)-6:]
		if offset[1:3] > "23" || offset[4:6] > "59" {
			return false
		}
	}
	return true
}
