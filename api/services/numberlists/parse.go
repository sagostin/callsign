// Package numberlists reads the lists of numbers that routing rules match
// (models.NumberList), and fetches those that come from an address.
package numberlists

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"callsign/models"
)

// row is a line of a list as it was written.
type row struct {
	at     string // where, for messages
	number string
	trunks []string
	send   string
}

// Parse reads a list in any of the forms CallSign takes:
//
//   - JSON: an array, or an object with a "numbers" array, of numbers or of
//     {"number", "trunks", "send"}
//   - CSV or plain text: a number on each line, then its trunks (";" between
//     them) and how to send it
//   - a dial plan file with lines such as
//     "Pattern_1,236338XXXX,itsp.ONE:XXXXXXXXXX,itsp.TWO:XXXXXXXXXX"
//
// It takes all of a list or none of it: a list with lines missing would
// send calls the wrong way without anyone noticing.
func Parse(country models.Country, data []byte) ([]models.NumberListEntry, error) {
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\ufeff")))
	var rows []row
	var err error
	switch {
	case len(data) == 0:
		return nil, errors.New("the list is empty")
	case data[0] == '[' || data[0] == '{':
		rows, err = readJSON(data)
	case data[0] == '<':
		return nil, errors.New("that's a web page, not a list")
	case bytes.HasPrefix(data, []byte("Pattern_")) || bytes.Contains(data, []byte("\nPattern_")):
		rows, err = readDialPlan(data)
	default:
		rows, err = readCSV(data)
	}
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errors.New("the list has no numbers")
	}
	if len(rows) > models.MaxListEntries {
		return nil, fmt.Errorf("the list has more than %d numbers", models.MaxListEntries)
	}
	type key struct {
		prefix string
		length int
	}
	seen := map[key]bool{}
	out := make([]models.NumberListEntry, 0, len(rows))
	for _, r := range rows {
		e := models.NumberListEntry{}
		if e.Prefix, e.Length, err = models.ParseListNumber(country, r.number); err != nil {
			return nil, fmt.Errorf("%s: %w", r.at, err)
		}
		if e.Send, err = models.SendForm(r.send); err != nil {
			return nil, fmt.Errorf("%s: %w", r.at, err)
		}
		for _, t := range r.trunks {
			if t = strings.TrimSpace(t); t == "" || slices.Contains(e.Trunks, t) {
				continue
			}
			if len(t) > 80 || strings.ContainsAny(t, "\r\n\t") {
				return nil, fmt.Errorf("%s: that isn't a trunk's name", r.at)
			}
			e.Trunks = append(e.Trunks, t)
		}
		if len(e.Trunks) > 8 {
			return nil, fmt.Errorf("%s: it names more than 8 trunks", r.at)
		}
		if k := (key{e.Prefix, e.Length}); !seen[k] { // the first one counts
			seen[k] = true
			out = append(out, e)
		}
	}
	return out, nil
}

func splitTrunks(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == '|' || r == ',' })
}

// names takes ["A", "B"] or "A;B".
type names []string

func (n *names) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*n = splitTrunks(one)
		return nil
	}
	return json.Unmarshal(b, (*[]string)(n))
}

// digits takes a string or a bare number.
type digits string

func (d *digits) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*d = digits(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*d = digits(n.String())
	return nil
}

func readJSON(data []byte) (rows []row, err error) {
	var items []json.RawMessage
	if data[0] == '{' {
		var o struct {
			Numbers []json.RawMessage `json:"numbers"`
		}
		if err := json.Unmarshal(data, &o); err != nil {
			return nil, errors.New("the list isn't valid JSON")
		}
		items = o.Numbers
	} else if err := json.Unmarshal(data, &items); err != nil {
		return nil, errors.New("the list isn't valid JSON")
	}
	for i, item := range items {
		at := fmt.Sprintf("Number %d", i+1)
		var n digits
		if json.Unmarshal(item, &n) == nil {
			rows = append(rows, row{at: at, number: string(n)})
			continue
		}
		var o struct {
			Number digits `json:"number"`
			Trunks names  `json:"trunks"`
			Send   string `json:"send"`
		}
		if json.Unmarshal(item, &o) != nil {
			return nil, fmt.Errorf(`%s isn't a number, or {"number", "trunks", "send"}`, at)
		}
		rows = append(rows, row{at, string(o.Number), o.Trunks, o.Send})
	}
	return rows, nil
}

func readCSV(data []byte) (rows []row, err error) {
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord, r.TrimLeadingSpace, r.Comment = -1, true, '#'
	number, trunks, send := 0, 1, 2
	for first := true; ; first = false {
		rec, err := r.Read()
		if err == io.EOF {
			return rows, nil
		}
		if err != nil {
			return nil, errors.New("the list isn't CSV or a number on each line")
		}
		if first && !strings.ContainsAny(rec[0], "0123456789") || first && slices.ContainsFunc(rec, func(s string) bool { return strings.EqualFold(strings.TrimSpace(s), "number") }) {
			number, trunks, send = -1, -1, -1
			for i, name := range rec {
				switch strings.ToLower(strings.TrimSpace(name)) {
				case "number", "numbers", "prefix":
					number = i
				case "trunk", "trunks":
					trunks = i
				case "send":
					send = i
				}
			}
			if number < 0 {
				return nil, errors.New(`the first line names the columns, but none is called "number"`)
			}
			continue
		}
		field := func(i int) string {
			if i < 0 || i >= len(rec) {
				return ""
			}
			return rec[i]
		}
		line, _ := r.FieldPos(0)
		if strings.TrimSpace(strings.Join(rec, "")) == "" {
			continue
		}
		rows = append(rows, row{fmt.Sprintf("Line %d", line), field(number), splitTrunks(field(trunks)), field(send)})
	}
}

// readDialPlan reads the lines that start with "Pattern_". The others (a
// name, a version, what to do with the rest) aren't numbers: what isn't on
// the list is for the next rule.
func readDialPlan(data []byte) (rows []row, err error) {
	for i, line := range strings.Split(string(data), "\n") {
		if line = strings.TrimSpace(line); !strings.HasPrefix(line, "Pattern_") {
			continue
		}
		at := fmt.Sprintf("Line %d", i+1)
		f := strings.Split(line, ",")
		if len(f) < 2 {
			return nil, fmt.Errorf("%s has no number", at)
		}
		r := row{at: at, number: f[1]}
		for j, t := range f[2:] {
			name, send, _ := strings.Cut(t, ":")
			if k := strings.Index(name, "."); k >= 0 { // the group it's in there
				name = name[k+1:]
			}
			if j > 0 && send != r.send {
				return nil, fmt.Errorf("%s sends the number differently to each trunk, which a list can't", at)
			}
			r.trunks, r.send = append(r.trunks, name), send
		}
		rows = append(rows, r)
	}
	return rows, nil
}
