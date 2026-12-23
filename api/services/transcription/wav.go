package transcription

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// Call recordings are stereo WAV files: FreeSWITCH (RECORD_STEREO) puts the
// recorded channel's own party on the left and the far end on the right.
// Sending each side alone tells us who said what, which providers can't
// reliably work out from a mix.

// wavInfo is what a PCM WAV file holds.
type wavInfo struct {
	channels      int
	sampleRate    int
	bitsPerSample int
	dataOff       int // where the samples start
	dataLen       int
}

var errNotPCM = errors.New("not a PCM WAV file")

// parseWAV reads a PCM WAV header. Anything else (compressed WAV, MP3)
// returns errNotPCM and is sent as it is.
func parseWAV(b []byte) (wavInfo, error) {
	var w wavInfo
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return w, errNotPCM
	}
	haveFmt := false
	for off := 12; off+8 <= len(b); {
		id := string(b[off : off+4])
		size := int(binary.LittleEndian.Uint32(b[off+4 : off+8]))
		body := off + 8
		switch id {
		case "fmt ":
			if size < 16 || body+16 > len(b) {
				return w, errNotPCM
			}
			format := binary.LittleEndian.Uint16(b[body:])
			w.channels = int(binary.LittleEndian.Uint16(b[body+2:]))
			w.sampleRate = int(binary.LittleEndian.Uint32(b[body+4:]))
			w.bitsPerSample = int(binary.LittleEndian.Uint16(b[body+14:]))
			// 0xFFFE (extensible) carries PCM too; its sub-format isn't
			// checked, FreeSWITCH writes plain PCM.
			if (format != 1 && format != 0xFFFE) || w.channels < 1 || w.sampleRate < 1 || w.bitsPerSample != 16 {
				return w, errNotPCM
			}
			haveFmt = true
		case "data":
			if !haveFmt {
				return w, errNotPCM
			}
			w.dataOff = body
			w.dataLen = size
			// A file still being written (or cut short) has a size that
			// runs past the end; use what is there.
			if size <= 0 || body+size > len(b) {
				w.dataLen = len(b) - body
			}
			w.dataLen -= w.dataLen % (w.channels * 2)
			return w, nil
		}
		off = body + size + size%2
	}
	return w, errNotPCM
}

// seconds is the audio's length.
func (w wavInfo) seconds() float64 {
	frame := w.channels * 2
	if frame == 0 || w.sampleRate == 0 {
		return 0
	}
	return float64(w.dataLen/frame) / float64(w.sampleRate)
}

// splitStereo returns one mono WAV per channel of a 16-bit stereo file.
func splitStereo(b []byte, w wavInfo) [2][]byte {
	frames := w.dataLen / 4
	var out [2][]byte
	for ch := 0; ch < 2; ch++ {
		buf := bytes.NewBuffer(make([]byte, 0, 44+frames*2))
		writeWAVHeader(buf, 1, w.sampleRate, frames*2)
		samples := make([]byte, frames*2)
		for i := 0; i < frames; i++ {
			src := w.dataOff + i*4 + ch*2
			samples[i*2], samples[i*2+1] = b[src], b[src+1]
		}
		buf.Write(samples)
		out[ch] = buf.Bytes()
	}
	return out
}

// silent reports whether a mono 16-bit track never rises above a whisper,
// so a side with nobody on it isn't sent (and billed).
func silent(wavFile []byte) bool {
	const threshold = 300 // of 32767; line noise sits well below speech
	for i := 44; i+1 < len(wavFile); i += 2 {
		v := int16(binary.LittleEndian.Uint16(wavFile[i:]))
		if v > threshold || v < -threshold {
			return false
		}
	}
	return true
}

func writeWAVHeader(buf *bytes.Buffer, channels, rate, dataLen int) {
	le := binary.LittleEndian
	buf.WriteString("RIFF")
	binary.Write(buf, le, uint32(36+dataLen))
	buf.WriteString("WAVEfmt ")
	binary.Write(buf, le, uint32(16))
	binary.Write(buf, le, uint16(1)) // PCM
	binary.Write(buf, le, uint16(channels))
	binary.Write(buf, le, uint32(rate))
	binary.Write(buf, le, uint32(rate*channels*2))
	binary.Write(buf, le, uint16(channels*2))
	binary.Write(buf, le, uint16(16))
	buf.WriteString("data")
	binary.Write(buf, le, uint32(dataLen))
}
