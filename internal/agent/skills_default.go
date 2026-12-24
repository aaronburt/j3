package agent

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

//go:embed skills/*.md
var defaultSkills embed.FS

// seededFile records the default skills written so far, by name, with a hash
// of what was written. It is not a .md file, so it is never listed as a skill.
const seededFile = ".defaults.json"

// SeedSkills writes the skills Jammy comes with into the skills folder. A
// default the user has not touched follows later releases; one they edited or
// deleted is left alone, as is a skill of their own with the same name.
func (b *Brain) SeedSkills() error {
	files, err := defaultSkills.ReadDir("skills")
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	record := filepath.Join(b.skillsDir(), seededFile)
	seeded := map[string]string{}
	raw, err := os.ReadFile(record)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	default:
		// Without a readable record every existing file counts as the user's.
		if json.Unmarshal(raw, &seeded) != nil || seeded == nil {
			seeded = map[string]string{}
		}
	}

	for _, f := range files {
		name := strings.TrimSuffix(f.Name(), ".md")
		want, err := defaultSkills.ReadFile("skills/" + f.Name())
		if err != nil {
			return err
		}
		have, err := os.ReadFile(b.skillPath(name))
		last, known := seeded[name]
		switch {
		case errors.Is(err, os.ErrNotExist):
			if known {
				continue // deleted by the user
			}
		case err != nil:
			return err
		case hashSkill(have) != hashSkill(want) && (!known || hashSkill(have) != last):
			continue // the user's own
		}
		if err := writeAtomic(b.skillPath(name), want); err != nil {
			return err
		}
		seeded[name] = hashSkill(want)
	}

	out, err := json.Marshal(seeded)
	if err != nil {
		return err
	}
	return writeAtomic(record, out)
}

func hashSkill(data []byte) string {
	sum := sha256.Sum256([]byte(normalizeNewlines(string(data))))
	return hex.EncodeToString(sum[:])
}
