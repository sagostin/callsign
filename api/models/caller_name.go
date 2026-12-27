package models

import (
	"regexp"
	"strings"
)

var (
	nameColon  = regexp.MustCompile(`\s*:\s*`)
	nameUnsafe = strings.NewReplacer("/", "-", `"`, "'", "<", "(", ">", ")", ";", ",")
)

// CallerNameText makes text safe to show as a caller's name. FreeSWITCH
// drops everything up to the last ":" or "/" in a name, so "Sales: Bob"
// reached phones as " Bob". It is sent as "Sales - Bob".
func CallerNameText(s string) string {
	return nameUnsafe.Replace(nameColon.ReplaceAllString(s, " - "))
}
