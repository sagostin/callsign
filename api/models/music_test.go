package models

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMusicStreams(t *testing.T) {
	root := t.TempDir()
	old := MusicRoot
	MusicRoot = root
	t.Cleanup(func() { MusicRoot = old })

	put := func(rel string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("8000/stock.wav")
	put("16000/stock.wav")
	put("8000/Smooth Jazz/a.mp3")
	put("8000/notes.txt")
	put("tenants/3/16000/ours.wav")
	put("tenants/3/8000/Holiday/b.ogg")
	put("tenants/4/8000/Empty/readme.txt")

	sys := SystemMusicStreams()
	if len(sys) != 2 || sys[0].Name != "default" || sys[1].Name != "default_smooth_jazz" {
		t.Fatalf("system streams = %+v", sys)
	}
	if r := sys[0].StreamRates(); len(r) != 2 || r[0] != 8000 || r[1] != 16000 {
		t.Fatalf("default rates = %v", r)
	}

	ten := TenantMusicStreams(3)
	if len(ten) != 2 || ten[0].Name != "tenant_3" || ten[1].Name != "tenant_3_holiday" || ten[1].Label != "Your music: Holiday" {
		t.Fatalf("tenant streams = %+v", ten)
	}
	if got := tenantUploadedMusic(3); got != "local_stream://tenant_3" {
		t.Fatalf("hold music = %q", got)
	}
	// A folder with no audio is no stream, and a tenant without music
	// holds to the server's.
	if s := TenantMusicStreams(4); len(s) != 0 {
		t.Fatalf("tenant 4 streams = %+v", s)
	}
	if got := tenantUploadedMusic(5); got != "" {
		t.Fatalf("no music: hold music = %q", got)
	}

	// No stock music installed: default is still offered.
	MusicRoot = t.TempDir()
	if s := SystemMusicStreams(); len(s) != 1 || s[0].Name != "default" {
		t.Fatalf("empty root: %+v", s)
	}
}
