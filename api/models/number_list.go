package models

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// NumberList is a list of numbers that routing rules can match: those local
// to an office, say. It's the provider's, or one tenant's own. Its numbers
// are uploaded, or fetched from an address on a schedule
// (services/numberlists). Calls only ever read the copy kept here.
type NumberList struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	TenantID    *uint  `json:"tenant_id" gorm:"index"` // nil for the provider's
	Name        string `json:"name" gorm:"size:80;not null"`
	Description string `json:"description" gorm:"size:200"`
	// Country is how numbers without a + are written. A tenant's list has
	// the tenant's.
	Country string `json:"country" gorm:"size:2"`

	// SourceURL is where the numbers are fetched from, empty for an
	// uploaded list. HeaderName and its sealed value go with the request.
	SourceURL    string `json:"source_url" gorm:"type:text"`
	HeaderName   string `json:"header_name" gorm:"size:64"`
	HeaderEnc    string `json:"-" gorm:"type:text"`
	EveryMinutes int    `json:"every_minutes" gorm:"default:0"`

	NextCheckAt *time.Time `json:"next_check_at,omitempty" gorm:"index"`
	CheckedAt   *time.Time `json:"checked_at,omitempty"` // the last try
	LoadedAt    *time.Time `json:"loaded_at,omitempty"`  // the last one that worked
	// LastError is why the last try didn't work: the numbers from before
	// stay in use. Shrunk is how many numbers it had, when it was turned
	// down for being much shorter.
	LastError string `json:"last_error,omitempty" gorm:"type:text"`
	Shrunk    int    `json:"shrunk,omitempty" gorm:"default:0"`
	ETag      string `json:"-" gorm:"column:etag;size:200"`

	Entries    int      `json:"entries" gorm:"default:0"`
	TrunkNames []string `json:"trunk_names" gorm:"serializer:json;type:text"` // those its rows name
}

// BeforeCreate generates the UUID.
func (l *NumberList) BeforeCreate(tx *gorm.DB) error {
	if l.UUID == uuid.Nil {
		l.UUID = uuid.New()
	}
	return nil
}

// NumberListEntry is a row of a list: every number that starts with Prefix.
type NumberListEntry struct {
	ID     uint   `json:"-" gorm:"primaryKey"`
	ListID uint   `json:"-" gorm:"uniqueIndex:idx_number_list_entry,priority:1;not null"`
	Prefix string `json:"prefix" gorm:"uniqueIndex:idx_number_list_entry,priority:2;size:24;not null"` // in international format
	// Length is how many digits the number has, 0 for any.
	Length int `json:"length,omitempty" gorm:"uniqueIndex:idx_number_list_entry,priority:3;not null"`
	// Trunks are the names of the trunks to use, in order, and Send how
	// they want the number (SendForm), for rules that go by them.
	Trunks []string `json:"trunks,omitempty" gorm:"serializer:json;type:text"`
	Send   string   `json:"send,omitempty" gorm:"size:32"`
}

// MaxListEntries is the most numbers a list has.
const MaxListEntries = 50000

// ErrListGone: the list was deleted, or its address changed, meanwhile.
var ErrListGone = errors.New("the list has changed meanwhile")

// ReplaceNumbers swaps the list's numbers for these, all at once.
func (l *NumberList) ReplaceNumbers(db *gorm.DB, entries []NumberListEntry, etag string) error {
	trunks := []string{}
	for i := range entries {
		entries[i].ID, entries[i].ListID = 0, l.ID
		for _, t := range entries[i].Trunks {
			if !slices.Contains(trunks, t) {
				trunks = append(trunks, t)
			}
		}
	}
	slices.Sort(trunks)
	now := time.Now()
	return db.Transaction(func(tx *gorm.DB) error {
		// Updating the list first makes a second refresh wait for this one.
		next := NumberList{Entries: len(entries), TrunkNames: trunks, LoadedAt: &now, CheckedAt: &now, ETag: etag}
		r := tx.Model(&NumberList{}).Where("id = ? AND source_url = ?", l.ID, l.SourceURL).
			Select("entries", "trunk_names", "loaded_at", "checked_at", "etag", "last_error", "shrunk").Updates(&next)
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected == 0 {
			return ErrListGone
		}
		if err := tx.Where("list_id = ?", l.ID).Delete(&NumberListEntry{}).Error; err != nil {
			return err
		}
		if err := tx.CreateInBatches(entries, 1000).Error; err != nil {
			return err
		}
		l.Entries, l.TrunkNames, l.LoadedAt, l.CheckedAt, l.ETag, l.LastError, l.Shrunk = len(entries), trunks, &now, &now, etag, "", 0
		return nil
	})
}

var (
	listNumberRE = regexp.MustCompile(`^(\+?)(\d+)([Xx]*)$`)
	sendFormRE   = regexp.MustCompile(`^\+?\d*X{7,}$`)
	listPunct    = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", ".", "", "\u00a0", "")
	// nationalLead is what a country's numbers start with at home.
	nationalLead = regexp.MustCompile(`^\^(\d?)(\??)`)
)

// ParseListNumber reads a number or the start of some: "+1236338",
// "236338" (as the country writes it) or "236338XXXX", where each X is any
// digit and says how long the number is.
func ParseListNumber(country Country, s string) (prefix string, length int, err error) {
	m := listNumberRE.FindStringSubmatch(listPunct.Replace(strings.TrimSpace(s)))
	if m == nil {
		return "", 0, fmt.Errorf("%q isn't a number", shorten(s))
	}
	digits, xs := m[2], len(m[3])
	if m[1] == "" {
		written := digits
		if full := country.ToE164(digits + strings.Repeat("5", xs)); strings.HasPrefix(full, "+") && len(full) > xs+1 {
			digits = full[1 : len(full)-xs]
		} else if xs > 0 {
			return "", 0, fmt.Errorf("%q isn't as long as a number in %s, or needs a + and its country code", shorten(s), country.Name)
		} else if abroad, ok := strings.CutPrefix(digits, country.ExitCode); ok && abroad != "" {
			digits = abroad
		} else {
			lead := nationalLead.FindStringSubmatch(country.National)
			home, had := strings.CutPrefix(digits, lead[1])
			if lead[1] != "" && lead[2] == "" && !had {
				return "", 0, fmt.Errorf("%q needs its %s in front, or a + and its country code", shorten(s), lead[1])
			}
			digits = country.CallingCode + home
		}
		if digits == country.CallingCode && written != "" && xs == 0 {
			return "", 0, fmt.Errorf("%q would be every number in %s", shorten(s), country.Name)
		}
	}
	if xs > 0 {
		length = len(digits) + xs
	}
	if len(digits)+xs > 15 {
		return "", 0, fmt.Errorf("%q is too long", shorten(s))
	}
	return "+" + digits, length, nil
}

func shorten(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s)
	if r := []rune(s); len(r) > 40 {
		return string(r[:40]) + "…"
	}
	return s
}

// SendForm tidies how a number is to be sent: digits to put in front, then
// an X for each of the number's last digits ("XXXXXXXXXX", "1XXXXXXXXXX").
func SendForm(s string) (string, error) {
	if s = strings.ToUpper(listPunct.Replace(strings.TrimSpace(s))); s == "" {
		return "", nil
	}
	if !sendFormRE.MatchString(s) || len(s) > 32 {
		return "", fmt.Errorf("%q isn't how to send a number: write an X for each of its digits, such as 1XXXXXXXXXX", shorten(s))
	}
	return s, nil
}

// sendAs writes number (in international format) in the form, "" if that
// would leave some of it out, or make it another number.
func sendAs(country Country, form, number string) string {
	digits := strings.TrimPrefix(number, "+")
	xs := strings.Count(form, "X")
	least := len(digits)
	if !country.IsInternational(number) {
		least -= len(country.CallingCode)
	}
	if form == "" || xs < least || xs > len(digits) {
		return ""
	}
	sent := strings.TrimRight(form, "X") + digits[len(digits)-xs:]
	if full := country.ToE164(sent); strings.HasPrefix(full, "+") && full != number {
		return ""
	}
	return sent
}

// RuleList is a rule's number list, kept with the rule. The numbers
// themselves are looked up for each call.
type RuleList struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
	// Not: the rule is for numbers that aren't on it.
	Not bool `json:"not,omitempty"`
	// Trunks are those the list's rows may name, when the rule goes by them.
	Trunks []Gateway `json:"trunks,omitempty"`
}

// ruleLists finds the lists of rules as they're loaded.
type ruleLists struct {
	db    *gorm.DB
	byID  map[uint]*NumberList
	trunk map[uint]Gateway
}

// of is route r's list, and why the rule can't be used without it. may says
// which trunks and lists r may use.
func (s *ruleLists) of(r *DefaultOutboundRoute, mayTrunk, mayList func(uint) bool) (*RuleList, string) {
	if r.NumberListID == nil {
		return nil, ""
	}
	id := *r.NumberListID
	l, known := s.byID[id]
	if !known {
		var found NumberList
		if s.db.Where("id = ?", id).Limit(1).Find(&found).RowsAffected > 0 {
			l = &found
		}
		s.byID[id] = l
	}
	switch {
	case l == nil:
		return nil, "its number list is gone"
	case l.TenantID != nil && (r.TenantID == nil || *l.TenantID != *r.TenantID), l.TenantID == nil && r.TenantID != nil && !mayList(id):
		return nil, "its number list isn't available to this tenant"
	case l.Entries == 0:
		return nil, "its number list is empty"
	}
	out := &RuleList{ID: id, Name: l.Name, Not: r.NotOnList}
	if r.ListTrunks && !r.NotOnList {
		for _, name := range l.TrunkNames {
			for id, g := range s.trunk {
				if strings.EqualFold(g.GatewayName, name) && mayTrunk(id) {
					out.Trunks = append(out.Trunks, g)
				}
			}
		}
	}
	return out, ""
}

// listLookup looks numbers up in lists while a call's rule is found.
type listLookup struct {
	db   *gorm.DB
	seen map[string]*NumberListEntry
	err  error
}

// WithLists lets number lists be looked up for the call.
func (c RouteCall) WithLists(db *gorm.DB) RouteCall {
	if c.lists == nil {
		c.lists = &listLookup{db: db, seen: map[string]*NumberListEntry{}}
	}
	return c
}

// find is the row of a list that number (in international format) is on:
// the most exact one.
func (s *listLookup) find(listID uint, number string) *NumberListEntry {
	if s == nil || !strings.HasPrefix(number, "+") {
		return nil
	}
	key := fmt.Sprint(listID, number)
	if e, ok := s.seen[key]; ok {
		return e
	}
	e, err := FindOnList(s.db, listID, number)
	if err != nil {
		s.err = err
	}
	s.seen[key] = e
	return e
}

// FindOnList is the row of a list that a number in international format is
// on, nil if it isn't.
func FindOnList(db *gorm.DB, listID uint, number string) (*NumberListEntry, error) {
	var prefixes []string
	for n := 2; n <= len(number) && n <= 24; n++ {
		prefixes = append(prefixes, number[:n])
	}
	var rows []NumberListEntry
	if err := db.Where("list_id = ? AND prefix IN ? AND length IN ?", listID, prefixes, []int{0, len(number) - 1}).
		Order("LENGTH(prefix) DESC, length DESC").Limit(1).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("look up number list: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

// allows reports whether a number that the rule's pattern takes passes the
// list as well, with the row it's on. An emergency number is on no list.
func (l *RuleList) allows(lists *listLookup, number string, emergency bool) (e *NumberListEntry, ok bool) {
	if l == nil {
		return nil, true
	}
	if !emergency {
		e = lists.find(l.ID, number)
	}
	return e, (e != nil) != l.Not
}

// trunksOf are the trunks that a row names and the rule may use, in order.
func (l *RuleList) trunksOf(e *NumberListEntry) (gws []Gateway) {
	if l == nil || e == nil {
		return nil
	}
	for _, name := range e.Trunks {
		for _, g := range l.Trunks {
			if strings.EqualFold(g.GatewayName, name) && !slices.ContainsFunc(gws, func(o Gateway) bool { return o.ID == g.ID }) {
				gws = append(gws, g)
			}
		}
	}
	return gws
}

// why says that a number is on the wrong side of the list.
func (l *RuleList) why() string {
	if l.Not {
		return "the number is on the list " + l.Name
	}
	return "the number isn't on the list " + l.Name
}
