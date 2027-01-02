package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/trunks"

	"github.com/gofiber/fiber/v2"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Trunks a tenant adds itself (models/tenant_trunk.go), and those of the
// provider's that are its own, to look at.

type tenantTrunkInput struct {
	Name           string `json:"name"`
	Description    string `json:"description"`
	Enabled        bool   `json:"enabled"`
	Host           string `json:"host"`
	Port           int    `json:"port"` // 0: the usual one
	Transport      string `json:"transport"`
	Register       bool   `json:"register"`
	Username       string `json:"username"`
	AuthUsername   string `json:"auth_username"`
	Password       string `json:"password"` // empty keeps the saved one
	Realm          string `json:"realm"`
	FromUser       string `json:"from_user"`
	FromDomain     string `json:"from_domain"`
	CallerIDInFrom bool   `json:"caller_id_in_from"`
	Ping           bool   `json:"ping"`
	InboundFrom    string `json:"inbound_from"`
	// SIPHeaders go on calls out. Left out keeps those saved, and a header
	// without a value keeps its own.
	SIPHeaders []models.SIPHeader `json:"sip_headers"`
}

type tenantTrunkView struct {
	ID uint `json:"id"`
	tenantTrunkInput
	HasPassword bool     `json:"has_password"`
	Managed     bool     `json:"managed"` // by the provider: only to look at
	State       string   `json:"state"`   // up, registered, connecting, down, off or unknown
	Problem     string   `json:"problem"`
	Rules       []string `json:"rules"`
}

const trunkPing = "30" // seconds between checks that the carrier answers

var (
	trunkHostRE = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])$`)
	// Names a carrier gives an account: no spaces, quotes or brackets, which
	// would end the SIP address they go into.
	trunkUserRE = regexp.MustCompile(`^[A-Za-z0-9.!~*'()&=+,;?/%#_@:|-]{0,128}$`)
)

// apply checks the input and puts it into the trunk.
func (in *tenantTrunkInput) apply(g *models.Gateway) error {
	in.Name, in.Host = strings.TrimSpace(in.Name), strings.ToLower(strings.TrimSpace(in.Host))
	if in.Name == "" {
		return errors.New("Enter a name")
	}
	if validSofiaName("gateway", in.Name) != nil {
		return errors.New("A trunk's name is letters, digits, '_', '-' or '.', up to 64")
	}
	if len(in.Description) > 200 {
		return errors.New("The description can be up to 200 characters")
	}
	ip, ipErr := netip.ParseAddr(in.Host)
	switch {
	case in.Host == "":
		return errors.New("Enter the carrier's address")
	case ipErr == nil && !ip.Is4():
		return errors.New("Use the carrier's name or its IPv4 address")
	case ipErr != nil && (len(in.Host) > 253 || !trunkHostRE.MatchString(in.Host)):
		return fmt.Errorf("%q isn't a host name or an IP address", in.Host)
	case in.Port < 0 || in.Port > 65535:
		return errors.New("The port is a number up to 65535")
	}
	proxy := in.Host
	if in.Port != 0 {
		proxy += ":" + strconv.Itoa(in.Port)
	}
	switch in.Transport {
	case "":
		in.Transport = "udp"
	case "udp", "tcp", "tls":
	default:
		return errors.New("The transport is UDP, TCP or TLS")
	}
	for _, f := range []struct{ name, value string }{{"username", in.Username}, {"sign-in name", in.AuthUsername}, {"From name", in.FromUser}, {"realm", in.Realm}, {"From domain", in.FromDomain}} {
		if !trunkUserRE.MatchString(f.value) {
			return fmt.Errorf("The %s has characters that can't be used", f.name)
		}
	}
	// The switch fills in ${…} in what it loads.
	if len(in.Password) > 128 || strings.Contains(in.Password, "${") || strings.ContainsFunc(in.Password, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return errors.New("The password can be up to 128 characters, without ${ or line breaks")
	}
	if in.Register && in.Username == "" {
		return errors.New("Enter the username to register with")
	}
	if _, err := models.ParseTrunkAddresses(in.InboundFrom); err != nil {
		return fmt.Errorf("Addresses that call in: %w", err)
	}
	if in.SIPHeaders == nil {
		in.SIPHeaders = models.SIPHeaderNames(g.SIPHeaders)
	}
	if trunks.Host(g.Proxy) != in.Host {
		for _, h := range in.SIPHeaders {
			if strings.TrimSpace(h.Value) == "" && g.ID != 0 {
				return fmt.Errorf("Enter the value of the SIP header %s again: it isn't sent to a new address without it", h.Name)
			}
		}
	}
	if err := g.SetHeaders(in.SIPHeaders); err != nil {
		return err
	}
	if in.Password != "" {
		g.Password = in.Password
	} else if g.Password != "" && (trunks.Host(g.Proxy) != in.Host || g.Realm != in.Realm) {
		return errors.New("Enter the password again: it isn't sent to a new address without it")
	}
	if in.Username == "" && in.AuthUsername == "" {
		g.Password = ""
	} else if in.Register && g.Password == "" {
		return errors.New("Enter the password to register with")
	}
	g.GatewayName, g.Description, g.Enabled, g.Proxy, g.Transport = in.Name, in.Description, in.Enabled, proxy, in.Transport
	g.Register, g.Username, g.AuthUsername, g.Realm = in.Register, in.Username, in.AuthUsername, in.Realm
	g.FromUser, g.FromDomain, g.CallerIDInFrom, g.InboundFrom = in.FromUser, in.FromDomain, in.CallerIDInFrom, strings.TrimSpace(in.InboundFrom)
	g.ProfileName, g.Context, g.Ping = "external", "public", ""
	if in.Ping {
		g.Ping = trunkPing
	}
	return nil
}

// trunkNameTaken reports whether another trunk has the name: the switch
// knows trunks by name only, whoever's they are.
func trunkNameTaken(db *gorm.DB, name string, id uint) bool {
	var n int64
	return db.Model(&models.Gateway{}).Where("LOWER(gateway_name) = ? AND id <> ?", strings.ToLower(name), id).Count(&n).Error != nil || n > 0
}

func splitProxy(proxy string) (host string, port int) {
	host = trunks.Host(proxy)
	if i := strings.LastIndex(proxy, ":"); i >= 0 {
		port, _ = strconv.Atoi(strings.SplitN(proxy[i+1:], ";", 2)[0])
	}
	return host, port
}

// ListTenantTrunks: GET /api/trunks
func (h *Handler) ListTenantTrunks(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	fail := func(err error) error {
		h.logError("GATEWAY", "ListTenantTrunks: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the trunks"})
	}
	limit, err := models.OwnTrunkLimit(h.DB, tenantID)
	if err != nil {
		return fail(err)
	}
	var list []models.Gateway
	if err := h.DB.Where("tenant_id = ?", tenantID).Order("gateway_name").Find(&list).Error; err != nil {
		return fail(err)
	}
	used, err := h.trunkRules(tenantID)
	if err != nil {
		return fail(err)
	}
	out := make([]tenantTrunkView, len(list))
	var wg sync.WaitGroup
	for i := range list {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = h.trunkView(&list[i], limit > 0, used[list[i].ID])
		}()
	}
	wg.Wait()
	return c.JSON(fiber.Map{"data": out, "limit": limit, "send_to": h.externalAddress()})
}

// trunkRules are the names of a tenant's rules by the trunk they use.
func (h *Handler) trunkRules(tenantID uint) (map[uint][]string, error) {
	var rules []models.DefaultOutboundRoute
	if err := tenantRules(h.DB, tenantID).Find(&rules).Error; err != nil {
		return nil, err
	}
	used := map[uint][]string{}
	for _, r := range rules {
		used[r.GatewayID] = append(used[r.GatewayID], r.Name)
		if r.Gateway2ID != nil {
			used[*r.Gateway2ID] = append(used[*r.Gateway2ID], r.Name)
		}
	}
	return used, nil
}

func (h *Handler) trunkView(g *models.Gateway, allowed bool, rules []string) tenantTrunkView {
	v := tenantTrunkView{ID: g.ID, Managed: !g.ByTenant, State: "unknown", Rules: rules}
	if rules == nil {
		v.Rules = []string{}
	}
	v.Name, v.Description, v.Enabled = g.GatewayName, g.Description, g.Enabled
	if g.ByTenant {
		host, port := splitProxy(g.Proxy)
		v.tenantTrunkInput = tenantTrunkInput{Name: g.GatewayName, Description: g.Description, Enabled: g.Enabled, Host: host, Port: port,
			Transport: g.Transport, Register: g.Register, Username: g.Username, AuthUsername: g.AuthUsername, Realm: g.Realm,
			FromUser: g.FromUser, FromDomain: g.FromDomain, CallerIDInFrom: g.CallerIDInFrom, Ping: g.Ping != "", InboundFrom: g.InboundFrom,
			SIPHeaders: models.SIPHeaderNames(g.SIPHeaders)}
		v.HasPassword = g.Password != ""
	}
	switch {
	case !g.Enabled:
		v.State = "off"
		return v
	case g.ByTenant && !allowed:
		v.State, v.Problem = "off", "your provider doesn't allow trunks of your own any more"
		return v
	}
	problem, usable := h.Trunks.Problem(g.ID)
	if v.Problem = problem; !usable {
		v.State = "off"
		return v
	}
	if h.Sentry != nil {
		for _, ip := range h.Trunks.Addresses(g.ID) {
			if h.Sentry.IsBanned(ip.String()) {
				v.Problem = fmt.Sprintf("the server blocks %s after wrong passwords or calls from there: ask your provider", ip)
			}
		}
	}
	if validSofiaName("gateway", g.GatewayName) == nil && fsConnected(h) {
		if out, err := fsAPIFunc(h, "sofia status gateway "+g.GatewayName); err == nil {
			v.State = trunkState(out)
		}
	}
	return v
}

// trunkFields reads the switch's answer about a trunk.
func trunkFields(out string) map[string]string {
	field := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if name, value, ok := strings.Cut(line, "\t"); ok {
			field[strings.TrimSpace(name)] = strings.TrimSpace(value)
		}
	}
	return field
}

// trunkState puts the switch's answer about a trunk in one word.
func trunkState(out string) string {
	field := trunkFields(out)
	switch {
	case field["State"] == "":
		return "unknown"
	case slices.Contains([]string{"UNREGED", "TRYING", "REGISTER"}, field["State"]):
		return "connecting"
	case !strings.HasPrefix(field["Status"], "UP"):
		return "down"
	case field["State"] == "REGED":
		return "registered"
	case field["State"] == "NOREG":
		return "up"
	}
	return "down"
}

// externalAddress is where carriers send calls, "" when it isn't known.
func (h *Handler) externalAddress() string {
	if !fsConnected(h) {
		return ""
	}
	out, err := fsAPIFunc(h, "sofia status profile external")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(out, "\n") {
		if name, value, ok := strings.Cut(line, "\t"); ok && strings.TrimSpace(name) == "URL" {
			_, addr, _ := strings.Cut(strings.TrimSpace(value), "@")
			return strings.SplitN(addr, ";", 2)[0]
		}
	}
	return ""
}

// CreateTenantTrunk: POST /api/trunks
func (h *Handler) CreateTenantTrunk(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Pick a tenant first"})
	}
	return h.saveTenantTrunk(c, &models.Gateway{TenantID: &tenantID, ByTenant: true})
}

// UpdateTenantTrunk: PUT /api/trunks/:id
func (h *Handler) UpdateTenantTrunk(c *fiber.Ctx) error {
	g, err := h.tenantTrunk(c)
	if g == nil {
		return err
	}
	return h.saveTenantTrunk(c, g)
}

// tenantTrunk finds a trunk the tenant added, or answers that there's none.
func (h *Handler) tenantTrunk(c *fiber.Ctx) (*models.Gateway, error) {
	id, _ := strconv.ParseUint(c.Params("id"), 10, 32)
	var g models.Gateway
	if h.DB.Where("id = ? AND tenant_id = ? AND by_tenant = ?", id, middleware.GetTenantID(c), true).First(&g).Error != nil {
		return nil, c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Trunk not found"})
	}
	return &g, nil
}

var errTrunkLimit = errors.New("limit")

func (h *Handler) saveTenantTrunk(c *fiber.Ctx, g *models.Gateway) error {
	bad := func(code int, format string, args ...any) error {
		return c.Status(code).JSON(fiber.Map{"error": fmt.Sprintf(format, args...)})
	}
	limit, err := models.OwnTrunkLimit(h.DB, *g.TenantID)
	if err != nil {
		return bad(http.StatusInternalServerError, "Couldn't save the trunk")
	}
	if limit == 0 {
		return bad(http.StatusForbidden, "Your provider doesn't allow trunks of your own")
	}
	var in tenantTrunkInput
	if err := c.BodyParser(&in); err != nil {
		return bad(http.StatusBadRequest, "Invalid request payload")
	}
	if err := in.apply(g); err != nil {
		return bad(http.StatusBadRequest, "%s", err)
	}
	if h.Trunks != nil {
		if err := h.Trunks.CheckHost(context.Background(), in.Host); err != nil {
			return bad(http.StatusBadRequest, "The trunk can't be saved: %s", err)
		}
	}
	taken := false
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if g.ID == 0 {
			// One at a time for a tenant, so two can't both be the last.
			if err := tx.Model(&models.RoutingGrant{}).Where("tenant_id = ? AND kind = ?", *g.TenantID, models.GrantOwnTrunks).
				Update("target_id", gorm.Expr("target_id")).Error; err != nil {
				return err
			}
			var n int64
			if err := tx.Model(&models.Gateway{}).Where("tenant_id = ? AND by_tenant = ?", *g.TenantID, true).Count(&n).Error; err != nil {
				return err
			}
			if n >= int64(limit) {
				return errTrunkLimit
			}
		}
		if taken = trunkNameTaken(tx, g.GatewayName, g.ID); taken {
			return gorm.ErrDuplicatedKey
		}
		return tx.Save(g).Error
	})
	switch {
	case taken:
		return bad(http.StatusConflict, "The name %s is taken on this server. Pick another.", g.GatewayName)
	case errors.Is(err, errTrunkLimit):
		return bad(http.StatusConflict, "Your provider allows %d of your own", limit)
	case err != nil:
		h.logError("GATEWAY", "saveTenantTrunk: "+err.Error(), h.reqFields(c, nil))
		return bad(http.StatusInternalServerError, "Couldn't save the trunk")
	}
	h.logInfo("GATEWAY", "Tenant trunk saved", h.reqFields(c, map[string]interface{}{"gateway_id": g.ID, "gateway_name": g.GatewayName}))
	h.trunksChanged()
	return c.JSON(fiber.Map{"data": fiber.Map{"id": g.ID, "name": g.GatewayName}})
}

// DeleteTenantTrunk: DELETE /api/trunks/:id
func (h *Handler) DeleteTenantTrunk(c *fiber.Ctx) error {
	g, err := h.tenantTrunk(c)
	if g == nil {
		return err
	}
	used, err := h.trunkRules(*g.TenantID)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't delete the trunk"})
	}
	if names := used[g.ID]; len(names) > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "These rules use it: " + strings.Join(names, ", ") + ". Change them first."})
	}
	var numbers []string
	if err := h.DB.Model(&models.Destination{}).Where("tenant_id = ? AND own_trunk_id = ?", *g.TenantID, g.ID).Order("destination_number").Pluck("destination_number", &numbers).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't delete the trunk"})
	}
	if len(numbers) > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "These numbers arrive on it: " + strings.Join(numbers, ", ") + ". Move or remove them first."})
	}
	if err := h.DB.Delete(g).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't delete the trunk"})
	}
	h.logInfo("GATEWAY", "Tenant trunk deleted", h.reqFields(c, map[string]interface{}{"gateway_id": g.ID, "gateway_name": g.GatewayName}))
	h.trunksChanged()
	return c.JSON(fiber.Map{"message": "Trunk deleted"})
}

// trunksChanged has rules, incoming calls and the switch go by the trunks as
// they are now.
func (h *Handler) trunksChanged() {
	h.flushXMLCache()
	if h.Trunks == nil {
		return
	}
	go func() {
		if err := h.Trunks.Sync(); err != nil {
			log.WithError(err).Warn("Trunks not up to date on the switch; trying again in a minute")
		}
	}()
}
