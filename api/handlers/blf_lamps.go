package handlers

import (
	"slices"

	"callsign/models"
)

// extensionLamps updates an extension's DND and forward BLF lamps after a
// save that changed them, so phone keys watching them follow the web.
func (h *Handler) extensionLamps(before, after *models.Extension) {
	if h.ESLManager == nil ||
		(before.DoNotDisturb == after.DoNotDisturb && before.ForwardAllEnabled == after.ForwardAllEnabled) {
		return
	}
	domain := h.tenantDomain(after.TenantID)
	if before.DoNotDisturb != after.DoNotDisturb {
		h.ESLManager.SendDNDPresence(after.Extension, domain, after.DoNotDisturb)
	}
	if before.ForwardAllEnabled != after.ForwardAllEnabled {
		h.ESLManager.SendForwardPresence(after.Extension, domain, after.ForwardAllEnabled)
	}
}

// callFlowLamps updates a call flow's BLF lamps after its mode may have
// changed.
func (h *Handler) callFlowLamps(f *models.CallFlow) {
	if h.ESLManager == nil {
		return
	}
	h.ESLManager.CallFlowLamps(f, h.tenantDomain(f.TenantID))
}

// refreshDomainAliases has the internal SIP profile re-read the tenant
// domains it serves (see withTenantDomains). A tenant's domain must be an
// alias of that profile for its phones' BLF keys to see presence.
func (h *Handler) refreshDomainAliases() {
	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return
	}
	h.flushXMLCache()
	h.ESLManager.SofiaRescan("internal")
}

func sameBool(a, b *bool) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// permissionsChanged reports whether a save changed what the extension may
// call or record, or the caller IDs it presents, which the cached
// directory entries (its devices' included) carry.
func permissionsChanged(before, after *models.Extension) bool {
	samePtr := (before.ProfileID == nil) == (after.ProfileID == nil) &&
		(before.ProfileID == nil || *before.ProfileID == *after.ProfileID)
	sameCOS := (before.ClassOfServiceID == nil) == (after.ClassOfServiceID == nil) &&
		(before.ClassOfServiceID == nil || *before.ClassOfServiceID == *after.ClassOfServiceID)
	sameLocation := (before.LocationID == nil) == (after.LocationID == nil) &&
		(before.LocationID == nil || *before.LocationID == *after.LocationID)
	sameLimit := func(a, b *int) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
	return !samePtr || !sameLimit(before.MaxCalls, after.MaxCalls) || !sameLimit(before.MaxPhones, after.MaxPhones) || !sameCOS || !sameLocation || before.TollAllow != after.TollAllow || !slices.Equal(before.Tags, after.Tags) ||
		!sameBool(before.RecordInbound, after.RecordInbound) || !sameBool(before.RecordOutbound, after.RecordOutbound) ||
		before.OutboundCallerIDName != after.OutboundCallerIDName || before.OutboundCallerIDNumber != after.OutboundCallerIDNumber ||
		before.EmergencyCallerIDName != after.EmergencyCallerIDName || before.EmergencyCallerIDNumber != after.EmergencyCallerIDNumber ||
		before.AccountCode != after.AccountCode || before.AllowedAddresses != after.AllowedAddresses
}

// flushTenantDirectory drops every cached directory entry of a tenant
// (extensions, devices with their own credentials, app registrations), in
// our cache and FreeSWITCH's. Call classes and recording live there.
func (h *Handler) flushTenantDirectory(tenantID uint) {
	var users, devices, apps []string
	h.DB.Model(&models.Extension{}).Where("tenant_id = ?", tenantID).Pluck("extension", &users)
	h.DB.Model(&models.Device{}).Where("tenant_id = ? AND registration_user <> ''", tenantID).Pluck("registration_user", &devices)
	h.DB.Model(&models.ClientRegistration{}).Where("tenant_id = ?", tenantID).Pluck("registration_user", &apps)
	h.flushDirectoryUsers(h.tenantDomain(tenantID), append(append(users, devices...), apps...))
}
