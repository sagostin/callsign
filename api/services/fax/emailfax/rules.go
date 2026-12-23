package emailfax

import (
	"fmt"
	"net/mail"
	"regexp"
	"strings"

	"callsign/services/fax/outbox"
)

// NormalizeSenders checks and tidies an allowed-sender list: each entry is
// an address (name@example.com) or a domain (@example.com or example.com,
// stored as @example.com).
func NormalizeSenders(in []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, raw := range in {
		for _, s := range strings.FieldsFunc(raw, func(c rune) bool { return c == ',' || c == ';' || c == '\n' || c == ' ' }) {
			s = strings.ToLower(strings.TrimSpace(s))
			switch {
			case s == "":
				continue
			case strings.HasPrefix(s, "@") || !strings.Contains(s, "@"):
				d := strings.TrimPrefix(s, "@")
				if !domainRE.MatchString(d) {
					return nil, fmt.Errorf("%q isn't an email address or domain", s)
				}
				s = "@" + d
			default:
				a, err := mail.ParseAddress(s)
				if err != nil || a.Address != s {
					return nil, fmt.Errorf("%q isn't an email address or domain", s)
				}
			}
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	return out, nil
}

var domainRE = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$`)

// SenderAllowed reports whether addr is on the list (as itself or by its
// domain).
func SenderAllowed(addr string, allowed []string) bool {
	addr = strings.ToLower(strings.TrimSpace(addr))
	at := strings.LastIndex(addr, "@")
	if at < 1 {
		return false
	}
	for _, a := range allowed {
		a = strings.ToLower(strings.TrimSpace(a))
		if a == addr || (strings.HasPrefix(a, "@") && a == addr[at:]) {
			return true
		}
	}
	return false
}

// Spoofed reports whether the receiving server found the sender forged:
// DMARC failed, or SPF failed with no DKIM signature passing. Without
// those headers it can't tell, and the allowed-sender list is the only
// check.
func Spoofed(authResults []string) bool {
	all := strings.ToLower(strings.Join(authResults, ";"))
	if strings.Contains(all, "dmarc=fail") {
		return true
	}
	return strings.Contains(all, "spf=fail") && !strings.Contains(all, "dkim=pass")
}

var (
	plusRE  = regexp.MustCompile(`^[^@+]+\+(\+?[0-9][0-9.-]{2,})@`)
	leadRE  = regexp.MustCompile(`(?i)^\s*(fax\s*to|fax|to)\b\s*:?\s*`)
	wordRE  = regexp.MustCompile(`[^\s,;]+`)
	areaRE  = regexp.MustCompile(`^\(\d{2,4}\)$`)
	phoneRE = regexp.MustCompile(`^\+?[0-9().-]+$`)
)

// minSubjectDigits: a word in the subject is a fax number only with at
// least this many digits, so "Invoice 2024" isn't dialled.
const minSubjectDigits = 7

// subjectNumbers splits the subject into the fax numbers it starts with
// (words of digits, "-", ".", "()", separated by spaces, commas or
// semicolons; "(555) 123-4567" is one) and the text after them. A word
// that looks meant as a number but isn't one (after a comma, or starting
// with "+") is an error rather than text, so no number is left out.
func subjectNumbers(s string) ([]string, string, error) {
	words := wordRE.FindAllStringIndex(s, -1)
	var nums []string
	rest := len(s)
	for i := 0; i < len(words); i++ {
		w := s[words[i][0]:words[i][1]]
		end := words[i][1]
		if areaRE.MatchString(w) && i+1 < len(words) {
			w += s[words[i+1][0]:words[i+1][1]]
			end = words[i+1][1]
		}
		digits := 0
		for _, c := range w {
			if c >= '0' && c <= '9' {
				digits++
			}
		}
		if !phoneRE.MatchString(w) || digits < minSubjectDigits {
			listed := i > 0 && strings.ContainsAny(s[words[i-1][1]:words[i][0]], ",;")
			if digits > 0 && (listed || strings.HasPrefix(w, "+")) {
				return nil, "", fmt.Errorf("%q isn't a fax number: write each number without spaces, separated by commas", w)
			}
			rest = words[i][0]
			break
		}
		nums = append(nums, w)
		if end != words[i][1] {
			i++
		}
	}
	if len(nums) == 0 {
		return nil, s, nil
	}
	return nums, strings.TrimLeft(strings.TrimSpace(s[min(rest, len(s)):]), ":-|– "), nil
}

// Recipients finds the fax numbers: in a To address with the number after
// a plus (fax+15551234567@example.com), else at the start of the subject
// ("555-123-4567, 555-765-4321 Contract"). It also returns the rest of the
// subject, for the cover page.
func Recipients(msg *Message) ([]string, string, error) {
	var raw []string
	for _, to := range msg.To {
		if m := plusRE.FindStringSubmatch(to); m != nil {
			raw = append(raw, m[1])
		}
	}
	subject := strings.TrimSpace(msg.Subject)
	if len(raw) == 0 {
		nums, rest, err := subjectNumbers(leadRE.ReplaceAllString(subject, ""))
		if err != nil {
			return nil, subject, err
		}
		if len(nums) == 0 {
			return nil, subject, fmt.Errorf("Put the fax number at the start of the subject, written without spaces, for example \"555-123-4567 Contract\"")
		}
		raw, subject = nums, rest
	}
	to, err := outbox.ParseRecipients(raw)
	return to, subject, err
}
