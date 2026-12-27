package featurecodes

import (
	"fmt"
	"os"
	"strings"

	"callsign/models"
	"callsign/services/oncall"

	log "github.com/sirupsen/logrus"
)

// answerOnCallAlert offers a new message to the person on call. Only
// pressing 2 takes it: a personal voicemail that picks up, or someone who
// hangs up, passes it on to the next person.
func answerOnCallAlert(ctx *ExecutionContext, token string) {
	a, ok := oncall.Answered(ctx.DB, ctx.TenantID, token)
	if !ok {
		log.WithField("uuid", ctx.UUID).Warn("On call: answered, but no alert matches the call")
		return
	}
	result := "Answered, but didn't take it"
	defer func() {
		if result != "" {
			oncall.PassOn(ctx.DB, a, result)
		}
	}()

	ctx.Conn.Execute("sleep", "800", true) // time to say hello
	intro := fmt.Sprintf("You are on call. There is a new voice message for %s, from %s.", a.MailboxName, spokenNumber(a.From))
	menu, heard := " To listen, press 1. To pass it on, press 3.", false
	for try := 0; try < menuTries && !ctx.hungUp(); {
		switch ctx.readDigits(ctx.spokenFile(intro+menu), 1, 1, 5000) {
		case "1":
			ctx.playMessage(a)
			intro, menu, heard, try = "", "To hear it again, press 1. To take care of it, press 2. To pass it on, press 3.", true, 0
			result = "Listened, but didn't take it"
		case "2":
			if !heard {
				try++
				continue
			}
			if oncall.Take(ctx.DB, a) {
				result = ""
				ctx.sayText("Thank you. Nobody else will be called about it. Goodbye.")
				return
			}
			result = "" // stopped meanwhile
			ctx.sayText("This message has already been dealt with. Goodbye.")
			return
		case "3":
			result = "Passed it on"
			ctx.sayText("Okay. The next person will be told. Goodbye.")
			return
		default:
			try++
		}
	}
}

func (ctx *ExecutionContext) playMessage(a *models.OnCallAlert) {
	var m models.VoicemailMessage
	if ctx.DB.Where("id = ? AND tenant_id = ?", a.MessageID, a.TenantID).Limit(1).Find(&m).RowsAffected == 0 || m.FilePath == "" {
		ctx.sayText("The message has been deleted.")
		return
	}
	if _, err := os.Stat(m.FilePath); err != nil {
		ctx.sayText("The recording is missing.")
		return
	}
	ctx.Conn.Execute("playback", m.FilePath, true)
}

// spokenNumber spaces a number's digits, so each is read out.
func spokenNumber(n string) string {
	n = strings.TrimPrefix(n, "+")
	if n == "" || strings.Trim(n, "0123456789") != "" {
		return "an unknown number"
	}
	return strings.Join(strings.Split(n, ""), " ")
}
