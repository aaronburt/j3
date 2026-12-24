package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSeedSkills(t *testing.T) {
	b := &Brain{Dir: t.TempDir()}
	seed := func() {
		t.Helper()
		if err := b.SeedSkills(); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(b.skillPath(name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	if err := b.SaveSkill("github-links", "Mine.", "my own way"); err != nil {
		t.Fatal(err)
	}
	mine := read("github-links")
	seed()

	files, err := defaultSkills.ReadDir("skills")
	if err != nil {
		t.Fatal(err)
	}
	skills, err := b.Skills()
	if err != nil {
		t.Fatal(err)
	}
	// Every default parses, or the model would never see it.
	if len(skills) != len(files) {
		t.Fatalf("listed %d skills for %d defaults: %+v", len(skills), len(files), skills)
	}
	if read("github-links") != mine {
		t.Fatal("overwrote the user's skill")
	}
	shipped := read("youtube-transcript")

	// An untouched default follows the release; stand in for an older one.
	old := "---\nname: youtube-transcript\ndescription: Old.\n---\nold"
	if err := os.WriteFile(b.skillPath("youtube-transcript"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(b.skillsDir(), seededFile)
	if err := os.WriteFile(record, []byte(`{"youtube-transcript":"`+hashSkill([]byte(old))+`","read-documents":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.DeleteSkill("read-documents"); err != nil {
		t.Fatal(err)
	}
	seed()
	if read("youtube-transcript") != shipped {
		t.Fatal("untouched default was not updated")
	}
	if _, err := os.Stat(b.skillPath("read-documents")); !os.IsNotExist(err) {
		t.Fatalf("deleted default came back: %v", err)
	}

	if err := b.SaveSkill("youtube-transcript", "Edited.", "edited"); err != nil {
		t.Fatal(err)
	}
	edited := read("youtube-transcript")
	seed()
	if read("youtube-transcript") != edited {
		t.Fatal("overwrote an edited default")
	}
}
