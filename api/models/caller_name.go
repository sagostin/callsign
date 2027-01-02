package models

import (
	"regexp"
	"strings"
)

var (
	nameColon  = regexp.MustCompile(`\s*:\s*`)
	nameUnsafe = strings.NewReplacer("/", "-", `"`, "'", "<", "(", ">", ")", ";", ",",
		"$", "", "\\", "", "\n", " ", "\r", " ", "\x00", "")
)

// CallerNameText makes text safe to show as a caller's name. FreeSWITCH
// drops everything up to the last ":" or "/" in a name, so "Sales: Bob"
// reached phones as " Bob". It is sent as "Sales - Bob".
// Nothing in a name is read as a variable.
func CallerNameText(s string) string {
	return nameUnsafe.Replace(nameColon.ReplaceAllString(s, " - "))
}
