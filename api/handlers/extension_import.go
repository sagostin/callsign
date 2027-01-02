package handlers

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"regexp"
	"slices"
	"strings"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Extensions and their phones from one file. Everything in it goes in, or
// nothing does. What is there already stays as it is, so the same file can
// be sent again.

const maxImportRows = 1000

// importColumns are the names a column may go by, without case, spaces or
// punctuation. Passwords are never read: every extension gets its own.
var importColumns = map[string]string{
	"extension": "number", "ext": "number", "number": "number", "extensionnumber": "number", "extno": "number",
	"name": "name", "displayname": "name", "fullname": "name",
	"firstname": "first", "first": "first", "givenname": "first",
	"lastname": "last", "last": "last", "surname": "last", "familyname": "last",
	"email": "email", "emailaddress": "email", "mail": "email",
	"voicemail": "voicemail", "voicemailenabled": "voicemail",
	"voicemailpin": "pin", "pin": "pin", "vmpin": "pin",
	"profile": "profile", "extensionprofile": "profile",
	"location": "location", "site": "site", "office": "site", "tags": "tags", "tag": "tags",
	"callerid": "callerid", "outboundcallerid": "callerid", "outboundcalleridnumber": "callerid", "calleridnumber": "callerid",
	"mac": "mac", "macaddress": "mac", "phonemac": "mac",
	"model": "model", "phonemodel": "model", "phone": "model",
	"make": "make", "manufacturer": "make", "brand": "make",
}

var (
	importNumberRe = regexp.MustCompile(`^\d{2,10}$`)
	importMACRe    = regexp.MustCompile(`^[0-9a-f]{12}$`)
	importPINRe    = regexp.MustCompile(`^\d{1,12}$`)
	notWord        = regexp.MustCompile(`[^\pL\pN]+`)
	callerIDMarks  = strings.NewReplacer(" ", "", "-", "", ".", "", "(", "", ")", "")
)

func importKey(s string) string { return notWord.ReplaceAllString(strings.ToLower(s), "") }

// What a line of the file does.
const (
	importAdd   = "add"   // a new extension, and its phone if it names one
	importPhone = "phone" // a phone for an extension that is there, or on an earlier line
	importSame  = "same"  // nothing: it is all there
)

type importRow struct {
	Line      int      `json:"line"`
	Action    string   `json:"action"`
	Extension string   `json:"extension"`
	Name      string   `json:"name"`
	Email     string   `json:"email"`
	Voicemail bool     `json:"voicemail"`
	Profile   string   `json:"profile"`
	Location  string   `json:"location"`
	Site      string   `json:"site"`
	Tags      []string `json:"tags"`
	CallerID  string   `json:"caller_id"`
	MAC       string   `json:"mac"`
	Phone     string   `json:"phone"` // make and model
	Problems  []string `json:"problems"`
	Notes     []string `json:"notes"`

	first, last, pin      string
	make, model           string
	profileID, locationID *uint
	siteID                *uint
	extensionID           uint // the one that is there
	addPhone              bool
}

func (r *importRow) problem(format string, a ...any) {
	r.Problems = append(r.Problems, fmt.Sprintf(format, a...))
}

// importPlan is what a file would do.
type importPlan struct {
	Rows       []*importRow `json:"rows"`
	Problems   []string     `json:"problems"` // with the whole file
	Notes      []string     `json:"notes"`
	Extensions int          `json:"extensions"` // to add
	Phones     int          `json:"phones"`     // to add
	Same       int          `json:"same"`       // lines that change nothing
	Bad        int          `json:"bad"`        // lines with a problem
	Done       bool         `json:"done"`
}

func (p *importPlan) ok() bool { return len(p.Problems) == 0 && p.Bad == 0 }

// readImport reads the file's lines by column.
func readImport(text string) (rows []map[string]string, lines []int, unused []string, err error) {
	return readTable(text, tableShape{columns: importColumns, max: maxImportRows, needs: func(has map[string]bool) string {
		if !has["number"] {
			return "The first line has to name the columns, and one of them has to be Extension"
		}
		return ""
	}})
}

// tableShape is what a kind of file may have in it.
type tableShape struct {
	columns   map[string]string // what a column's name means
	max       int               // lines
	firstWins bool              // of two columns for the same thing, rather than refusing the file
	needs     func(has map[string]bool) string
}

// readTable reads a file's lines by column. The columns can be in any order,
// and separated by commas, semicolons or tabs.
func readTable(text string, shape tableShape) (rows []map[string]string, lines []int, unused []string, err error) {
	text = strings.TrimPrefix(text, "\ufeff")
	head, _, _ := strings.Cut(strings.TrimLeft(text, "\r\n"), "\n")
	r := csv.NewReader(bytes.NewBufferString(text))
	for _, sep := range []rune{';', '\t'} {
		if strings.Count(head, string(sep)) > strings.Count(head, string(r.Comma)) {
			r.Comma = sep
		}
	}
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	all, lineNos := [][]string{}, []int{}
	for {
		rec, e := r.Read()
		if rec == nil && e != nil {
			var pe *csv.ParseError
			if errors.As(e, &pe) {
				return nil, nil, nil, fmt.Errorf("Line %d can't be read: check its quotes", pe.StartLine)
			}
			break
		}
		if strings.TrimSpace(strings.Join(rec, "")) == "" {
			continue
		}
		n, _ := r.FieldPos(0)
		all, lineNos = append(all, rec), append(lineNos, n)
	}
	if len(all) == 0 {
		return nil, nil, nil, errors.New("The file is empty")
	}
	cols, seen := make([]string, len(all[0])), map[string]bool{}
	for i, h := range all[0] {
		col := shape.columns[importKey(h)]
		switch {
		case col == "":
			if h = strings.TrimSpace(h); h != "" {
				unused = append(unused, h)
			}
		case seen[col] && shape.firstWins:
			unused, col = append(unused, strings.TrimSpace(h)), ""
		case seen[col]:
			return nil, nil, nil, fmt.Errorf("Two columns are for the same thing: %q and one before it", strings.TrimSpace(h))
		}
		cols[i], seen[col] = col, true
	}
	if msg := shape.needs(seen); msg != "" {
		return nil, nil, nil, errors.New(msg)
	}
	if len(all) == 1 {
		return nil, nil, nil, errors.New("There are no lines below the column names")
	}
	if len(all)-1 > shape.max {
		return nil, nil, nil, fmt.Errorf("A file can have %d lines. Split it into smaller ones", shape.max)
	}
	for _, rec := range all[1:] {
		row := map[string]string{}
		for i, v := range rec {
			if i < len(cols) && cols[i] != "" {
				row[cols[i]] = strings.TrimSpace(v)
			}
		}
		rows = append(rows, row)
	}
	return rows, lineNos[1:], unused, nil
}

// named finds rows by name, and says so when a name fits none or several.
type named map[string][]uint

func loadNamed(db *gorm.DB, model any, tenantID uint) (named, error) {
	var rows []struct {
		ID   uint
		Name string
	}
	if err := db.Model(model).Where("tenant_id = ?", tenantID).Select("id", "name").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := named{}
	for _, r := range rows {
		k := strings.ToLower(strings.TrimSpace(r.Name))
		out[k] = append(out[k], r.ID)
	}
	return out, nil
}

func (n named) find(r *importRow, what, name string) *uint {
	if name == "" {
		return nil
	}
	switch ids := n[strings.ToLower(name)]; len(ids) {
	case 1:
		return &ids[0]
	case 0:
		r.problem("There is no %s called %q", what, name)
	default:
		r.problem("%d %ss are called %q", len(ids), what, name)
	}
	return nil
}

type phoneModel struct{ make, model string }

// phoneModels lists the phones there are templates for.
func phoneModels(db *gorm.DB, tenantID uint) ([]phoneModel, error) {
	var rows []models.DeviceTemplate
	err := db.Where("(tenant_id = ? OR tenant_id IS NULL) AND enabled = ? AND manufacturer <> '' AND model <> ''", tenantID, true).
		Select("manufacturer", "model").Find(&rows).Error
	var out []phoneModel
	for _, t := range rows {
		if m := (phoneModel{t.Manufacturer, t.Model}); !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out, err
}

// findPhoneModel takes "T54W", "Yealink T54W", or a make and a model.
func findPhoneModel(list []phoneModel, mk, model string) (found []phoneModel) {
	want, whole := importKey(model), importKey(mk+model)
	for _, m := range list {
		full := importKey(m.make + m.model)
		if full == whole || full == want || mk == "" && importKey(m.model) == want {
			found = append(found, m)
		}
	}
	return found
}

// planImport works out what a file would do. It changes nothing.
func planImport(db *gorm.DB, tenantID uint, text string) (*importPlan, error) {
	p := &importPlan{Rows: []*importRow{}, Problems: []string{}, Notes: []string{}}
	cells, lines, unused, err := readImport(text)
	if err != nil {
		p.Problems = append(p.Problems, err.Error())
		return p, nil
	}
	if len(unused) > 0 {
		p.Notes = append(p.Notes, "Columns that aren't used: "+strings.Join(unused, ", "))
	}

	profiles, err := loadNamed(db, &models.ExtensionProfile{}, tenantID)
	if err != nil {
		return nil, err
	}
	locations, err := loadNamed(db, &models.Location{}, tenantID)
	if err != nil {
		return nil, err
	}
	sites, err := loadNamed(db, &models.Site{}, tenantID)
	if err != nil {
		return nil, err
	}
	phones, err := phoneModels(db, tenantID)
	if err != nil {
		return nil, err
	}
	taken, err := models.ExtensionNumberCheck(db, tenantID)
	if err != nil {
		return nil, err
	}
	var exts []models.Extension
	if err := db.Where("tenant_id = ?", tenantID).Select("id", "extension", "effective_caller_id_name").Find(&exts).Error; err != nil {
		return nil, err
	}
	there := map[string]models.Extension{}
	for _, e := range exts {
		there[e.Extension] = e
	}
	var macs []string
	for _, c := range cells {
		if mac := importMAC(c["mac"]); mac != "" {
			macs = append(macs, mac)
		}
	}
	devices := map[string]models.Device{}
	if len(macs) > 0 {
		var rows []models.Device
		if err := db.Preload("Lines").Where("mac IN ?", macs).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, d := range rows {
			devices[d.MAC] = d
		}
	}

	byNumber, byMAC, boxes := map[string]*importRow{}, map[string]int{}, 0
	for i, c := range cells {
		r := &importRow{Line: lines[i], Extension: c["number"], first: c["first"], last: c["last"], Name: c["name"],
			Email: c["email"], Profile: c["profile"], Location: c["location"], Site: c["site"], Tags: []string{}, Problems: []string{}, Notes: []string{}}
		p.Rows = append(p.Rows, r)
		if r.Name == "" {
			r.Name = strings.TrimSpace(r.first + " " + r.last)
		}
		if r.first == "" && r.last == "" {
			r.first, r.last, _ = strings.Cut(r.Name, " ")
		}
		r.readPhone(c, phones)

		earlier, known := byNumber[r.Extension], there[r.Extension]
		switch {
		case r.Extension == "":
			r.problem("There is no extension number")
		case !importNumberRe.MatchString(r.Extension):
			r.problem("An extension number is 2 to 10 digits")
		case earlier != nil:
			// Someone's second phone is a second line with their number.
			r.Action = importPhone
			if r.MAC == "" || r.Name != "" && !strings.EqualFold(r.Name, earlier.Name) {
				r.problem("Extension %s is on line %d too", r.Extension, earlier.Line)
			}
			r.Name, r.extensionID = earlier.Name, earlier.extensionID
		case known.ID != 0:
			r.Action, r.extensionID = importPhone, known.ID
			if r.Name != "" && known.EffectiveCallerIDName != "" && !strings.EqualFold(r.Name, known.EffectiveCallerIDName) {
				r.Notes = append(r.Notes, fmt.Sprintf("It stays as it is, called %s", known.EffectiveCallerIDName))
			}
			if known.EffectiveCallerIDName != "" {
				r.Name = known.EffectiveCallerIDName
			}
		default:
			r.Action = importAdd
			if err := r.readPerson(db, tenantID, c, profiles, locations, sites); err != nil {
				return nil, err
			}
			if models.IsEmergencyNumber(r.Extension) || r.Extension == models.EmergencyTestNumber {
				r.problem("%s is an emergency number", r.Extension)
			} else if why := taken(r.Extension); why != "" {
				r.problem("%s", why)
			}
		}
		if r.Extension != "" && earlier == nil {
			byNumber[r.Extension] = r
		}

		if r.MAC != "" {
			d, have := devices[r.MAC]
			switch {
			case byMAC[r.MAC] > 0:
				r.problem("This phone is on line %d too", byMAC[r.MAC])
			case have && d.TenantID == tenantID && r.extensionID != 0 && slices.ContainsFunc(d.Lines, func(l models.DeviceLine) bool {
				return l.ExtensionID != nil && *l.ExtensionID == r.extensionID
			}):
				// It is set up already.
			case have && d.TenantID == tenantID:
				r.problem("The phone with this MAC address is already here, for someone else. Add the extension to it under Devices")
			case have:
				r.problem("A phone with this MAC address already exists")
			default:
				r.addPhone = true
			}
			byMAC[r.MAC] = r.Line
		}
		if r.Action == importPhone && !r.addPhone {
			r.Action = importSame
		}

		switch {
		case len(r.Problems) > 0:
			p.Bad++
			continue
		case r.Action == importSame:
			p.Same++
		case r.Action == importAdd:
			p.Extensions++
			if r.Voicemail {
				boxes++
			}
		}
		if r.addPhone {
			p.Phones++
		}
	}

	for _, l := range []struct {
		what   models.LimitResource
		name   string
		adding int
		stops  bool
	}{
		{models.LimitExtensions, "extensions", p.Extensions, true},
		{models.LimitDevices, "phones", p.Phones, true},
		{models.LimitVoicemailBoxes, "voicemail boxes", boxes, false},
	} {
		if l.adding == 0 {
			continue
		}
		err := models.CheckTenantLimit(db, tenantID, l.what, l.adding)
		if err == nil {
			continue
		}
		le, ok := models.AsLimitError(err)
		if !ok {
			return nil, err
		}
		msg := fmt.Sprintf("The plan allows %d %s. There are %d now, and the file has %d more", le.Limit, l.name, le.Used, l.adding)
		if l.stops {
			p.Problems = append(p.Problems, msg)
		} else {
			p.Notes = append(p.Notes, msg+". Some people will have no mailbox")
		}
	}
	return p, nil
}

// importMAC is a MAC address the way devices keep it, or "" if it isn't one.
func importMAC(s string) string {
	s = strings.ToLower(strings.ReplaceAll(models.NormalizeMAC(s), " ", ""))
	if !importMACRe.MatchString(s) {
		return ""
	}
	return s
}

func (r *importRow) readPhone(c map[string]string, list []phoneModel) {
	r.Phone = strings.TrimSpace(c["make"] + " " + c["model"])
	if c["mac"] == "" {
		if c["model"] != "" {
			r.Notes = append(r.Notes, "No phone is added: it has no MAC address")
		}
		return
	}
	if r.MAC = importMAC(c["mac"]); r.MAC == "" {
		r.problem("%q isn't a MAC address. It has 12 characters, 0 to 9 and A to F", c["mac"])
		return
	}
	if c["model"] == "" {
		r.make = c["make"]
		r.Notes = append(r.Notes, "The phone can't fetch its settings until you choose its model")
		return
	}
	switch found := findPhoneModel(list, c["make"], c["model"]); len(found) {
	case 1:
		r.make, r.model = found[0].make, found[0].model
		r.Phone = r.make + " " + r.model
	case 0:
		r.problem("There is no template for the phone %q. Leave the model empty to choose one later", r.Phone)
	default:
		r.problem("More than one make has a %s. Add the make", c["model"])
	}
}

// readPerson reads what a new extension is made with.
func (r *importRow) readPerson(db *gorm.DB, tenantID uint, c map[string]string, profiles, locations, sites named) error {
	if r.Name == "" {
		r.Name = "Extension " + r.Extension
		r.first, r.last = "Extension", r.Extension
	}
	if r.Email != "" {
		if a, err := mail.ParseAddress(r.Email); err != nil || a.Address != r.Email || !strings.Contains(r.Email[strings.LastIndex(r.Email, "@"):], ".") {
			r.problem("%q isn't an email address", r.Email)
		}
	}
	switch strings.ToLower(c["voicemail"]) {
	case "", "yes", "y", "true", "on", "1", "enabled":
		r.Voicemail = true
	case "no", "n", "false", "off", "0", "disabled":
	default:
		r.problem("Voicemail is yes or no, and here it's %q", c["voicemail"])
	}
	if r.pin = c["pin"]; r.pin != "" {
		if !importPINRe.MatchString(r.pin) {
			r.problem("A voicemail PIN is up to 12 digits")
		} else if err := models.CheckVoicemailPIN(db, tenantID, r.pin); err != nil {
			var inv *models.SettingInvalidError
			if !errors.As(err, &inv) {
				return err
			}
			r.problem("Voicemail %s", inv.Msg)
		}
	}
	if tags, err := models.NormalizeTags(strings.FieldsFunc(c["tags"], func(c rune) bool { return c == ',' || c == ';' || c == ' ' })); err != nil {
		r.problem("%s", sentence(err))
	} else {
		r.Tags = tags
	}
	r.CallerID = callerIDMarks.Replace(c["callerid"])
	if !models.ValidCallerIDNumber(r.CallerID) {
		r.problem("The caller ID has to be digits, optionally starting with +")
	}
	r.profileID = profiles.find(r, "profile", r.Profile)
	r.locationID = locations.find(r, "location", r.Location)
	r.siteID = sites.find(r, "site", r.Site)
	return nil
}

// apply makes the plan's extensions and phones. It returns the extensions.
func (p *importPlan) apply(tx *gorm.DB, tenant *models.Tenant) ([]models.Extension, error) {
	var made []models.Extension
	ids := map[string]uint{}
	for _, r := range p.Rows {
		if r.Action == importAdd {
			ext := models.Extension{
				TenantID: tenant.ID, Extension: r.Extension, Password: generateRandomPassword(16), Enabled: true,
				Domain: tenant.Domain, UserContext: tenant.Domain,
				EffectiveCallerIDName: r.Name, EffectiveCallerIDNumber: r.Extension, OutboundCallerIDNumber: r.CallerID,
				DirectoryFirstName: r.first, DirectoryLastName: r.last, DirectoryVisible: true,
				VoicemailEnabled: r.Voicemail, VoicemailPassword: r.pin, VoicemailMailTo: r.Email,
				ProfileID: r.profileID, LocationID: r.locationID, SiteID: r.siteID, Tags: r.Tags,
			}
			if err := tx.Create(&ext).Error; err != nil {
				return nil, fmt.Errorf("extension %s: %w", r.Extension, err)
			}
			if !r.Voicemail { // gorm writes the column default for a false bool
				if err := tx.Model(&ext).Update("voicemail_enabled", false).Error; err != nil {
					return nil, err
				}
				ext.VoicemailEnabled = false
			}
			ids[r.Extension] = ext.ID
			made = append(made, ext)
		}
		if !r.addPhone {
			continue
		}
		id := r.extensionID
		if id == 0 {
			id = ids[r.Extension]
		}
		d := models.Device{TenantID: tenant.ID, MAC: r.MAC, Name: r.Name, Manufacturer: r.make, Model: r.model,
			DeviceType: models.DeviceTypeProvisioned, LocationID: r.locationID, Enabled: true}
		if err := tx.Omit(clause.Associations).Create(&d).Error; err != nil {
			return nil, fmt.Errorf("phone %s: %w", r.MAC, err)
		}
		if err := saveDeviceLines(tx, d.ID, []deviceLineInput{{LineNumber: 1, ExtensionID: &id, Label: r.Name, LineType: "line"}}); err != nil {
			return nil, err
		}
	}
	return made, nil
}

// importInput is the file. Its name keeps the PINs in it out of the audit log.
type importInput struct {
	Text string `json:"secret_text"`
}

// phonesAllowed adds a problem when the file has phones and the admin may
// not add any.
func (p *importPlan) phonesAllowed(c *fiber.Ctx) {
	if p.Phones > 0 && !middleware.CanAdmin(c, models.AreaDevices, models.AccessManage) {
		p.Problems = append(p.Problems, "Your account can't add phones. Take the MAC address column out of the file")
	}
}

// CheckExtensionImport: POST /api/extensions/import/check says what a file
// would do.
func (h *Handler) CheckExtensionImport(c *fiber.Ctx) error {
	var in importInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	p, err := planImport(h.DB, middleware.GetTenantID(c), in.Text)
	if err != nil {
		h.logError("API", "CheckExtensionImport: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The file couldn't be checked"})
	}
	p.phonesAllowed(c)
	return c.JSON(fiber.Map{"data": p})
}

// ImportExtensions: POST /api/extensions/import. With a problem anywhere in
// the file, nothing is saved and the answer says what to fix.
func (h *Handler) ImportExtensions(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var in importInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	var p *importPlan
	var made []models.Extension
	var tenant models.Tenant
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		// One import at a time for a tenant.
		q := tx
		if tx.Dialector.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := q.First(&tenant, tenantID).Error; err != nil {
			return err
		}
		var err error
		if p, err = planImport(tx, tenantID, in.Text); err != nil {
			return err
		}
		if p.phonesAllowed(c); !p.ok() {
			return nil
		}
		made, err = p.apply(tx, &tenant)
		return err
	})
	if err != nil {
		h.logError("API", "ImportExtensions: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The file couldn't be imported. Nothing was saved"})
	}
	if !p.ok() {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Nothing was saved. Fix what is marked and try again", "data": p})
	}
	for i := range made {
		if err := h.freeMailboxNumber(tenantID, made[i].Extension, made[i].ID); err != nil {
			h.logError("API", "ImportExtensions: old mailbox: "+err.Error(), h.reqFields(c, nil))
			continue
		}
		h.syncExtensionMailbox(&made[i])
	}
	var numbers []string
	for _, r := range p.Rows {
		if r.Action != importSame {
			numbers = append(numbers, r.Extension)
		}
	}
	h.flushDirectoryUsers(tenant.Domain, numbers)
	p.Done = true
	return c.JSON(fiber.Map{"data": p})
}
