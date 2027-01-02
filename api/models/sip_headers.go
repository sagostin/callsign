package models

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gorm.io/gorm"
)

// SIPHeader goes on every call sent out on a trunk, such as a token the
// carrier knows the account by. Its value is treated as a password: once
// saved it is sent to the carrier and shown to nobody.
type SIPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

const (
	maxSIPHeaders     = 10
	maxSIPHeaderValue = 256
)

var (
	sipHeaderRE      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,63}$`)
	sipHeaderValueRE = regexp.MustCompile(`^[ -~]+$`)
	// Headers the call itself needs, in full and short form, and those that
	// say who is calling, which follow the caller ID and hidden numbers.
	ownSIPHeaders = strings.Fields(`via v from f to t call-id i cseq contact m max-forwards route record-route path
		content-type c content-length l content-encoding e content-disposition content-language mime-version
		authorization proxy-authorization www-authenticate proxy-authenticate authentication-info
		require proxy-require supported k unsupported allow allow-events u accept accept-encoding accept-language
		expires min-expires min-se session-expires x event o refer-to r referred-by b replaces join rack rseq
		subscription-state subject s user-agent server date timestamp warning retry-after reason
		p-asserted-identity p-preferred-identity remote-party-id privacy identity identity-info y diversion history-info
		alert-info call-info`)
)

// MergeSIPHeaders checks the headers of a form and fills in the values left
// empty, which stay as saved.
func MergeSIPHeaders(in, saved []SIPHeader) ([]SIPHeader, error) {
	if len(in) > maxSIPHeaders {
		return nil, fmt.Errorf("A trunk can have %d SIP headers", maxSIPHeaders)
	}
	out := make([]SIPHeader, 0, len(in))
	for _, h := range in {
		h.Name, h.Value = strings.TrimSpace(h.Name), strings.TrimSpace(h.Value)
		same := func(o SIPHeader) bool { return strings.EqualFold(o.Name, h.Name) }
		switch low := strings.ToLower(h.Name); {
		case h.Name == "":
			return nil, errors.New("Enter the SIP header's name")
		case !sipHeaderRE.MatchString(h.Name):
			return nil, fmt.Errorf("%q isn't a SIP header's name: use letters, digits and dashes", h.Name)
		case slices.Contains(ownSIPHeaders, low) || strings.HasPrefix(low, "x-callsign") || strings.HasPrefix(low, "x-fs-"):
			return nil, fmt.Errorf("The SIP header %s can't be set here: the system fills it in", h.Name)
		case slices.ContainsFunc(out, same):
			return nil, fmt.Errorf("The SIP header %s is there twice", h.Name)
		}
		if h.Value == "" {
			i := slices.IndexFunc(saved, same)
			if i < 0 {
				return nil, fmt.Errorf("Enter a value for the SIP header %s", h.Name)
			}
			h.Value = saved[i].Value
		}
		// The switch fills in ${…} in what it loads.
		if len(h.Value) > maxSIPHeaderValue || !sipHeaderValueRE.MatchString(h.Value) || strings.Contains(h.Value, "${") {
			return nil, fmt.Errorf("The value of the SIP header %s can be up to %d plain characters, without ${ or line breaks", h.Name, maxSIPHeaderValue)
		}
		out = append(out, h)
	}
	return out, nil
}

// SIPHeaderNames are the headers without their values.
func SIPHeaderNames(list []SIPHeader) []SIPHeader {
	out := make([]SIPHeader, len(list))
	for i, h := range list {
		out[i].Name = h.Name
	}
	return out
}

// AfterFind puts the names of the trunk's headers where the API shows them.
func (g *Gateway) AfterFind(*gorm.DB) error {
	g.Headers = SIPHeaderNames(g.SIPHeaders)
	return nil
}

// SetHeaders takes a form's headers, and shows only their names after.
func (g *Gateway) SetHeaders(in []SIPHeader) error {
	list, err := MergeSIPHeaders(in, g.SIPHeaders)
	if err != nil {
		return err
	}
	g.SIPHeaders, g.Headers = list, SIPHeaderNames(list)
	return nil
}
