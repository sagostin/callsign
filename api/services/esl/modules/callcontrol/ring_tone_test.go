package callcontrol

import (
	"fmt"
	"slices"
	"testing"

	"callsign/models"
)

// The ring an extension asks for: its own, else its profile's, unless the
// number or ring group sent one. It goes no further than its own phones.
func TestExtensionRingTone(t *testing.T) {
	b := newBench(t)
	const header = "set sip_h_Alert-Info=<http://127.0.0.1>;info="
	n := 0
	for _, own := range []string{"", "mine"} {
		for _, prof := range []string{"", "shop"} {
			for _, sent := range []bool{false, true} {
				p := models.ExtensionProfile{TenantID: 1, Name: fmt.Sprint(own, prof, sent), RingTone: prof}
				b.must(b.db.Create(&p).Error)
				b.must(b.db.Model(&models.Extension{}).Where("extension = '1001'").Updates(map[string]interface{}{"ring_tone": own, "profile_id": p.ID}).Error)
				n++
				apps := b.call(fmt.Sprint("tone-", n), "1002", false, []string{"NO_ANSWER"}, func(ctx *callContext) {
					ctx.alertSet = sent
					b.svc.handleExtensionCall(ctx)
				})
				want := own
				if want == "" {
					want = prof
				}
				set := slices.Index(apps, header+want)
				unset := slices.Index(apps, "unset sip_h_Alert-Info")
				ring := slices.Index(apps, "bridge user/1001@a.test")
				if sent || want == "" {
					if unset >= 0 || slices.ContainsFunc(apps, func(a string) bool { return len(a) >= len(header) && a[:len(header)] == header }) {
						t.Errorf("own %q profile %q sent %v: touched the ring: %q", own, prof, sent, apps)
					}
				} else if set < 0 || ring < set || unset < ring {
					t.Errorf("own %q profile %q: %q", own, prof, apps)
				}
			}
		}
	}
}
