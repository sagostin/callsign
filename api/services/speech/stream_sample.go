package speech

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"time"

	"callsign/models"
)

// StreamSample streams Sample to a profile's streaming interface, as a live
// call's audio would be, and gives the text that came back.
func StreamSample(ctx context.Context, p *models.SpeechProfile) (string, error) {
	st, err := NewStreamer(p)
	if err != nil {
		return "", err
	}
	s, err := st.Open(ctx)
	if err != nil {
		return "", err
	}
	defer s.Close()
	sent := make(chan error, 1)
	go func() { sent <- streamAll(ctx, s, samplePCM()) }()
	for {
		select {
		case ev, open := <-s.Events():
			switch {
			case !open:
				return "", errors.New("the provider closed the stream without a final text")
			case ev.Err != nil:
				return "", ev.Err
			case ev.Final && ev.Text == "":
				return "", errors.New("the provider answered, but with no text")
			case ev.Final:
				return ev.Text, nil
			}
		case err := <-sent:
			if err != nil {
				return "", err
			}
			sent = nil
		case <-ctx.Done():
			return "", errors.New("the provider gave no final text in time")
		}
	}
}

// streamAll sends pcm in 20 ms frames, a few times faster than it was spoken.
func streamAll(ctx context.Context, s StreamSession, pcm []int16) error {
	const frame = StreamRate / 50
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for len(pcm) > 0 {
		n := min(frame, len(pcm))
		if err := s.Write(pcm[:n]); err != nil {
			return err
		}
		pcm = pcm[n:]
		select {
		case <-tick.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return s.Commit()
}

// samplePCM is Sample's audio, which is 16 kHz mono like a session's.
func samplePCM() []int16 {
	_, data, _ := bytes.Cut(Sample, []byte("data"))
	data = data[min(4, len(data)):] // the length
	pcm := make([]int16, len(data)/2)
	for i := range pcm {
		pcm[i] = int16(binary.LittleEndian.Uint16(data[i*2:]))
	}
	return pcm
}
