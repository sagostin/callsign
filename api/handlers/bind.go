package handlers

import (
	"encoding/json"
	"reflect"
	"strings"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// identityFields are never taken from a request body when updating a record
// that was loaded from the database.
var identityFields = []string{"ID", "UUID", "TenantID", "CreatedAt", "DeletedAt"}

// bindRecord parses the request body onto a record that was loaded from the
// database (scoped to the caller's tenant), keeping its identity fields and
// its associations.
//
// Without this, an "id" or "tenant_id" in the body replaces the loaded
// values, and GORM's Save then updates whichever row the body named, in any
// tenant, or moves the record to another tenant. Associations (has-many,
// belongs-to) are kept for the same reason: Save upserts child rows by their
// id and points them at this record, so a body naming another tenant's child
// rows would take them over. Child rows have their own endpoints.
func bindRecord(c *fiber.Ctx, record interface{}) error {
	v := reflect.ValueOf(record).Elem()
	var keep [][]int
	for _, sf := range reflect.VisibleFields(v.Type()) {
		if !sf.IsExported() || sf.Anonymous {
			continue
		}
		if isIdentityField(sf.Name) || isAssociation(sf) {
			keep = append(keep, sf.Index)
		}
	}
	saved := make([]reflect.Value, len(keep))
	for i, idx := range keep {
		f := v.FieldByIndex(idx)
		saved[i] = reflect.New(f.Type()).Elem()
		saved[i].Set(f)
	}
	// Decoding into a pointer that is set writes to what it points at, which
	// the saved fields above and any copy the caller made share. Give the
	// record its own.
	for _, sf := range reflect.VisibleFields(v.Type()) {
		if !sf.IsExported() || sf.Anonymous || sf.Type.Kind() != reflect.Pointer {
			continue
		}
		if f := v.FieldByIndex(sf.Index); !f.IsNil() {
			own := reflect.New(sf.Type.Elem())
			own.Elem().Set(f.Elem())
			f.Set(own)
		}
	}
	// JSON decoding into a map that already holds values merges the keys,
	// so a body that drops a key (e.g. a feature code's params) would keep
	// the old value. A map named in the body replaces the stored one. The
	// same goes for the items of a list.
	var present map[string]json.RawMessage
	if json.Unmarshal(c.Body(), &present) == nil {
		for _, sf := range reflect.VisibleFields(v.Type()) {
			if !sf.IsExported() || sf.Anonymous || (sf.Type.Kind() != reflect.Map && sf.Type.Kind() != reflect.Slice) {
				continue
			}
			if _, ok := present[jsonName(sf)]; ok {
				f := v.FieldByIndex(sf.Index)
				f.Set(reflect.Zero(f.Type()))
			}
		}
	}
	err := c.BodyParser(record)
	for i, idx := range keep {
		v.FieldByIndex(idx).Set(saved[i])
	}
	return err
}

func isIdentityField(name string) bool {
	for _, n := range identityFields {
		if n == name {
			return true
		}
	}
	return false
}

func isAssociation(sf reflect.StructField) bool {
	tag := sf.Tag.Get("gorm")
	return strings.Contains(tag, "foreignKey") || strings.Contains(tag, "many2many")
}

// jsonName is the JSON key encoding/json uses for a struct field.
func jsonName(sf reflect.StructField) string {
	name, _, _ := strings.Cut(sf.Tag.Get("json"), ",")
	if name == "" {
		return sf.Name
	}
	return name
}

// onlyNamed keeps the columns the request body names, so a save that leaves
// a field out doesn't reset it. cols is keyed by the fields' JSON names.
func onlyNamed(body []byte, cols map[string]interface{}) map[string]interface{} {
	var named map[string]json.RawMessage
	_ = json.Unmarshal(body, &named)
	out := map[string]interface{}{}
	for k, v := range cols {
		if _, ok := named[k]; ok {
			out[k] = v
		}
	}
	return out
}

// turnedOff picks the switches a request turns off, by column. A new row
// takes the column's default for false, so on-by-default ones need
// createWithOff.
func turnedOff(body []byte, switches map[string]bool) map[string]interface{} {
	out := map[string]interface{}{}
	for name, on := range switches {
		if !on && jsonHasKey(body, name) {
			out[name] = false
		}
	}
	return out
}

// createWithOff creates a row, then turns off what turnedOff found.
func createWithOff(db *gorm.DB, row interface{}, off map[string]interface{}) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(row).Error; err != nil || len(off) == 0 {
			return err
		}
		// Without hooks: they check the row, not this change.
		if err := tx.Model(row).UpdateColumns(off).Error; err != nil {
			return err
		}
		return tx.First(row).Error
	})
}
