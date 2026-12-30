package audio

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestShown(t *testing.T) {
	for _, err := range []error{ErrNotAudio, ErrEmpty, ErrTooLong} {
		if !Shown(err) {
			t.Errorf("%v isn't shown", err)
		}
	}
	if Shown(errors.New("/usr/share/x: permission denied")) {
		t.Error("a path would be shown")
	}
}

// Without the program, the error says so and nothing is left behind.
func TestConvertWithoutTool(t *testing.T) {
	old := Command
	Command = "no-such-program"
	t.Cleanup(func() { Command = old })
	dir := t.TempDir()
	src := filepath.Join(dir, "in")
	os.WriteFile(src, []byte("x"), 0o600)
	if _, err := Convert(context.Background(), src, Out{Path: filepath.Join(dir, "out", "a.wav"), Rate: 8000}); !errors.Is(err, ErrNoTool) {
		t.Errorf("got %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "out", "*")); len(left) != 0 {
		t.Errorf("left %v", left)
	}
	if s := Seconds(src); s != 0 {
		t.Errorf("a file that isn't audio is %v s long", s)
	}
}
