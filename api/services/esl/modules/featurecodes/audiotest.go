package featurecodes

import "callsign/models"

// Audio tests (audio.test; *43, *44 and *45 by default): something to
// listen to while finding out where a call's sound goes missing.

const (
	promptEchoTest  = "ivr/ivr-echo_your_audio_back.wav" // "After the tone, I will echo your audio back to you."
	promptHangUpEnd = "ivr/ivr-hangup_to_end_test.wav"

	// testTone is 1004 Hz, the usual line test frequency, turned down so it
	// doesn't hurt in a headset.
	testTone = "tone_stream://v=-13;%(1000,0,1004);loops=-1"

	// audioTestLimit ends a test nobody hung up, in seconds.
	audioTestLimit = "+600 NORMAL_CLEARING"
)

// audioTestSteps are the applications a test runs, the last of which goes
// on until the caller hangs up. music is what the caller's calls hold to,
// "" for the server's default.
func audioTestSteps(test, music string) [][2]string {
	switch test {
	case "music":
		if music == "" {
			music = "local_stream://default"
		}
		return [][2]string{{"playback", music}}
	case "tone":
		return [][2]string{{"playback", testTone}}
	}
	return [][2]string{{"playback", promptEchoTest}, {"playback", promptHangUpEnd}, {"playback", promptBeep}, {"echo", ""}}
}

func handleAudioTest(ctx *ExecutionContext) {
	music := ""
	if ctx.Params["test"] == "music" {
		var ext *models.Extension
		var me models.Extension
		if ctx.AuthExt != "" && ctx.DB.Where("tenant_id = ? AND extension = ?", ctx.TenantID, ctx.AuthExt).First(&me).Error == nil {
			ext = &me
		}
		music = models.HoldMusic(ctx.DB, ctx.TenantID, ext)
	}
	ctx.Conn.Execute("sched_hangup", audioTestLimit, true)
	for _, step := range audioTestSteps(ctx.Params["test"], music) {
		if _, err := ctx.Conn.Execute(step[0], step[1], true); err != nil {
			return // hung up
		}
	}
	// Still here: the last one never ends by itself, so it couldn't play.
	ctx.Conn.Execute("playback", promptError, true)
}
