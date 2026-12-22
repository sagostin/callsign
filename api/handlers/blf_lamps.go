package handlers

import "callsign/models"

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
