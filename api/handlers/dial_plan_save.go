package handlers

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"callsign/models"

	"gorm.io/gorm"
)

// checkDialPlan checks what makes a tenant's dial plan work: a name, XML the
// switch can read, and rows it can run. A plan without a context goes in the
// tenant's own, which its calls use. Rows are nil when the request leaves
// them alone.
func checkDialPlan(dp *models.Dialplan, details []models.DialplanDetail, origXML, domain string, creating bool) error {
	dp.DialplanName = strings.TrimSpace(dp.DialplanName)
	if dp.DialplanName == "" {
		return errors.New("give the dial plan a name (dialplan_name)")
	}
	if dp.DialplanContext == "" {
		dp.DialplanContext = domain
	}
	if strings.TrimSpace(dp.DialplanXML) == "" {
		dp.DialplanXML = ""
	} else if dp.DialplanXML != origXML {
		if err := checkDialplanXML(dp.DialplanXML); err != nil {
			return err
		}
	}
	if len(details) > 0 {
		return checkDialplanRows(details)
	}
	if creating && dp.DialplanXML == "" {
		return errors.New("add a condition and an action (details)")
	}
	return nil
}

// checkDialplanRows checks that the rows start with a condition, since the
// switch ignores actions outside one, and do something.
func checkDialplanRows(details []models.DialplanDetail) error {
	rows := append([]models.DialplanDetail(nil), details...)
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].DetailGroup != rows[j].DetailGroup {
			return rows[i].DetailGroup < rows[j].DetailGroup
		}
		return rows[i].DetailOrder < rows[j].DetailOrder
	})
	if rows[0].DetailType != "condition" {
		return errors.New("a dial plan starts with a condition")
	}
	acts := false
	for _, d := range rows {
		switch d.DetailType {
		case "condition":
			if strings.TrimSpace(d.ConditionField) == "" || d.ConditionExpression == "" {
				return errors.New("every condition needs a field and a pattern")
			}
		case "action", "anti-action":
			if strings.TrimSpace(d.ActionApplication) == "" {
				return errors.New("every action needs an application")
			}
			acts = true
		default:
			return fmt.Errorf("unknown row type %q: use condition, action or anti-action", d.DetailType)
		}
	}
	if !acts {
		return errors.New("add at least one action")
	}
	return nil
}

// checkDialplanXML checks hand-written XML. It is placed as it is among the
// tenant's other plans, so a missing tag would stop every call.
func checkDialplanXML(s string) error {
	dec := xml.NewDecoder(strings.NewReader(s))
	depth, found := 0, false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("the XML can't be read: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if depth == 0 {
				if t.Name.Local != "extension" {
					return fmt.Errorf("the XML must be <extension> elements only, not <%s>", t.Name.Local)
				}
				found = true
			}
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(t)) != "" {
				return errors.New("the XML has text outside <extension>")
			}
		case xml.Directive, xml.ProcInst:
			return errors.New("the XML must be <extension> elements only")
		}
	}
	if !found {
		return errors.New("the XML has no <extension>")
	}
	return nil
}

// createDialPlan saves a new plan and its rows. The column's default is on,
// which GORM uses in place of "off", so that is set afterwards.
func createDialPlan(db *gorm.DB, dp *models.Dialplan) error {
	off := !dp.Enabled
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(dp).Error; err != nil {
			return err
		}
		if !off {
			return nil
		}
		dp.Enabled = false
		return tx.Model(dp).Update("enabled", false).Error
	})
}

// updateDialPlan saves a plan, and its rows if there are any, together.
func updateDialPlan(db *gorm.DB, dp *models.Dialplan, details []models.DialplanDetail) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(dp).Error; err != nil {
			return err
		}
		if len(details) == 0 {
			return nil
		}
		if err := tx.Where("dialplan_uuid = ?", dp.UUID).Delete(&models.DialplanDetail{}).Error; err != nil {
			return err
		}
		for i := range details {
			details[i].DialplanUUID = dp.UUID
		}
		return tx.Create(&details).Error
	})
}
