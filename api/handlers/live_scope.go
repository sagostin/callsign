package handlers

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// Live call control talks to FreeSWITCH, which knows nothing about tenants,
// so every call UUID or listing a tenant sends is checked here before it
// reaches an ESL command.

var channelUUIDRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// liveScope is the tenant a live-control request is limited to. all is true
// only for a system admin who has not picked a tenant.
type liveScope struct {
	all       bool
	tenantID  uint
	domain    string
	extension string // set for a plain user: they may act only on their own calls
}

func (h *Handler) liveScopeFor(c *fiber.Ctx) liveScope {
	role := middleware.GetRole(c)
	tenantID := middleware.GetTenantID(c)
	if role == models.RoleSystemAdmin && tenantID == 0 {
		return liveScope{all: true}
	}
	s := liveScope{tenantID: tenantID, domain: h.tenantDomain(tenantID)}
	if role == models.RoleUser {
		s.extension = h.callerExtension(c, tenantID)
	}
	return s
}

// isTenantAdmin reports whether the caller is a system or tenant admin.
// Anyone else, including a caller with no role, is a plain user.
func isTenantAdmin(c *fiber.Ctx) bool {
	claims := middleware.GetClaims(c)
	return claims != nil && (claims.Role == models.RoleSystemAdmin || claims.Role == models.RoleTenantAdmin)
}

// callerExtension is the extension number of a plain user: the one an
// extension login was issued for, or the one linked to the user account.
func (h *Handler) callerExtension(c *fiber.Ctx, tenantID uint) string {
	var ext models.Extension
	if id := middleware.GetExtensionID(c); id > 0 {
		if h.DB.Select("extension").Where("id = ? AND tenant_id = ?", id, tenantID).First(&ext).Error == nil {
			return ext.Extension
		}
		return ""
	}
	var u models.User
	if h.DB.Select("extension").First(&u, middleware.GetUserID(c)).Error == nil {
		return u.Extension
	}
	return ""
}

// callerExtensionID is the id of a plain user's extension (see
// callerExtension), or 0 if they have none.
func (h *Handler) callerExtensionID(c *fiber.Ctx, tenantID uint) uint {
	if id := middleware.GetExtensionID(c); id > 0 {
		var n int64
		h.DB.Model(&models.Extension{}).Where("id = ? AND tenant_id = ?", id, tenantID).Count(&n)
		if n == 0 {
			return 0
		}
		return id
	}
	num := h.callerExtension(c, tenantID)
	if num == "" {
		return 0
	}
	var ext models.Extension
	if h.DB.Select("id").Where("tenant_id = ? AND extension = ?", tenantID, num).First(&ext).Error != nil {
		return 0
	}
	return ext.ID
}

// ExtensionOf is the extension linked to a user account in its own tenant,
// or 0.
func (h *Handler) ExtensionOf(claims *middleware.Claims) uint {
	var u models.User
	if claims.TenantID == nil || h.DB.Select("extension").First(&u, claims.UserID).Error != nil || u.Extension == "" {
		return 0
	}
	var ext models.Extension
	h.DB.Select("id").Where("tenant_id = ? AND extension = ?", *claims.TenantID, u.Extension).Limit(1).Find(&ext)
	return ext.ID
}

// checkChannel returns an error unless uuid is a well-formed channel UUID on
// a call the scope may control. FreeSWITCH channel variables decide the
// tenant: the channel's domain must be the tenant's, and for a plain user
// the channel must be one of their own extension's legs.
func (h *Handler) checkChannel(s liveScope, uuid string) error {
	if !channelUUIDRe.MatchString(uuid) {
		return fmt.Errorf("invalid call UUID")
	}
	if s.all {
		return nil
	}
	if s.domain == "" {
		return fmt.Errorf("call not found")
	}
	getvar := func(name string) string { return h.channelVar(uuid, name) }
	domain := getvar("domain_name")
	if domain == "" {
		domain = getvar("dialed_domain")
	}
	if domain != s.domain {
		return fmt.Errorf("call not found")
	}
	if s.extension != "" {
		if getvar("user_name") != s.extension && getvar("dialed_user") != s.extension &&
			getvar("caller_id_number") != s.extension {
			return fmt.Errorf("call not found")
		}
	}
	return nil
}

// channelVar reads a channel variable of a well-formed call UUID; "" when
// it's unset, the call is gone or FreeSWITCH can't be asked.
func (h *Handler) channelVar(uuid, name string) string {
	if h.ESLManager == nil || h.ESLManager.Client == nil {
		return ""
	}
	out, err := h.ESLManager.Client.API(fmt.Sprintf("uuid_getvar %s %s", uuid, name))
	if err != nil {
		return ""
	}
	out = strings.TrimSpace(out)
	if out == "_undef_" || strings.HasPrefix(out, "-ERR") {
		return ""
	}
	return out
}

// filterChannelsJSON keeps the rows of "show channels as json" that belong
// to the scope's domain, in the same JSON shape.
func filterChannelsJSON(raw string, s liveScope) string {
	if s.all {
		return raw
	}
	var doc struct {
		RowCount int                      `json:"row_count"`
		Rows     []map[string]interface{} `json:"rows"`
	}
	if json.Unmarshal([]byte(raw), &doc) != nil {
		return `{"row_count":0,"rows":[]}`
	}
	keep := doc.Rows[:0]
	for _, row := range doc.Rows {
		ctx, _ := row["context"].(string)
		presence, _ := row["presence_id"].(string)
		if s.domain != "" && (ctx == s.domain || strings.HasSuffix(presence, "@"+s.domain)) {
			keep = append(keep, row)
		}
	}
	doc.Rows, doc.RowCount = keep, len(keep)
	out, _ := json.Marshal(doc)
	return string(out)
}

// filterSofiaRegistrations keeps the registration blocks of
// "sofia status profile X reg" whose user is in the scope's domain. Blocks
// are separated by blank lines; the header and footer are kept.
func filterSofiaRegistrations(raw string, s liveScope) string {
	if s.all {
		return raw
	}
	blocks := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n\n")
	var out []string
	for _, b := range blocks {
		isReg := strings.Contains(b, "Call-ID:") || strings.Contains(b, "\nUser:") || strings.HasPrefix(b, "User:")
		if !isReg {
			out = append(out, b)
			continue
		}
		for _, line := range strings.Split(b, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "User:") {
				if s.domain != "" && strings.HasSuffix(strings.TrimSpace(line), "@"+s.domain) {
					out = append(out, b)
				}
				break
			}
		}
	}
	return strings.Join(out, "\n\n")
}

var (
	extensionRe  = regexp.MustCompile(`^[0-9A-Za-z_.\-]{1,32}$`)
	dialNumberRe = regexp.MustCompile(`^\+?[0-9*#]{1,32}$`)
)
