package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	MemoryCap        = 8192
	maxDescription   = 200
	skillsDirName    = "skills"
	soulFileName     = "SOUL.md"
	memoryFileName   = "MEMORY.md"
	heartbeatName    = "HEARTBEAT.md"
	invalidSkillName = "invalid skill name"
)

// defaultHeartbeat is HEARTBEAT.md until the user edits it.
const defaultHeartbeat = `Planning a goal:
- Ask me for what you need before you save it, not in a step for later.
- Make each step one thing that can be finished and ticked off. Never join work that can be done now to something that waits.
- Get to a useful answer or recommendation first. If it is worth watching afterwards, make "keep watching" its own last step.

Working on a goal:
- Every step counts as not done until you have proof, such as the prices, links or test results you found.
- Go through every unfinished step each time. Tick it off if you can prove it is done, otherwise finish it now.
- Do not be lazy. Keep going until the work is really done, not until it looks good enough. If one search or site fails, try others.
- Never say that there is nothing to report, or that you are waiting, without having looked again this time.
- Give me your best answer so far, with what it is based on, even while some of it is still uncertain.
- If nothing can be done yet, wait as long as makes sense before looking again.

Asking me:
- If something is unclear and my answer would change the result, first do everything that does not depend on it, then ask me. For anything smaller, make a sensible assumption, say what it is and carry on.
- Ask closed questions: a choice of 2 to 4 answers with your recommendation first, or a short form filled in with your best guesses.
- Ask for everything you need in one go, and never ask again for what I have already told you.
`

// oldHeartbeat is the default of earlier versions, which covered check-ins
// only. A file that still says this was saved without being changed.
const oldHeartbeat = `When you wake to work on one of my goals:
- Do everything that can be done now, not just the next step.
- Come to me only when you cannot go on without me, or have a result worth telling me.
- If nothing can be done yet, wait as long as makes sense before looking again.
`

var (
	ErrInvalidSkillName        = errors.New(invalidSkillName)
	ErrInvalidSkillDescription = errors.New("invalid skill description")
	ErrInvalidSkill            = errors.New("invalid skill")
	skillNameRE                = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
)

type Brain struct {
	mu  sync.Mutex
	Dir string
}

type Skill struct {
	Name        string
	Description string
}

func normalizeNewlines(s string) string {
	return strings.ReplaceAll(s, "\r\n", "\n")
}

func readOr(path, fallback string) (string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return fallback, nil
	}
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (b *Brain) soulPath() string   { return filepath.Join(b.Dir, soulFileName) }
func (b *Brain) memoryPath() string { return filepath.Join(b.Dir, memoryFileName) }
func (b *Brain) skillsDir() string  { return filepath.Join(b.Dir, skillsDirName) }
func (b *Brain) skillPath(name string) string {
	return filepath.Join(b.skillsDir(), name+".md")
}

func (b *Brain) soulLocked() (string, error) {
	return readOr(b.soulPath(), systemPrompt)
}

func (b *Brain) memoryLocked() (string, error) {
	return readOr(b.memoryPath(), "")
}

func (b *Brain) Soul() (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.soulLocked()
}

func (b *Brain) SetSoul(s string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return writeAtomic(b.soulPath(), []byte(s))
}

func (b *Brain) heartbeatPath() string { return filepath.Join(b.Dir, heartbeatName) }

// Heartbeat returns HEARTBEAT.md, the user's instructions for planning and
// working on goals.
// Like SOUL.md, no tool writes it.
func (b *Brain) Heartbeat() (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, err := readOr(b.heartbeatPath(), defaultHeartbeat)
	if strings.TrimSpace(normalizeNewlines(s)) == strings.TrimSpace(oldHeartbeat) {
		s = defaultHeartbeat
	}
	return s, err
}

func (b *Brain) SetHeartbeat(s string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return writeAtomic(b.heartbeatPath(), []byte(s))
}

func (b *Brain) Memory() (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.memoryLocked()
}

func (b *Brain) SetMemory(s string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return writeAtomic(b.memoryPath(), []byte(s))
}

func joinLines(cur, text string) string {
	if cur != "" && !strings.HasSuffix(cur, "\n") {
		cur += "\n"
	}
	return cur + text
}

func replaceOnce(cur, old, new string) (string, error) {
	if old == "" {
		return "", errors.New("old text must not be empty")
	}
	if n := strings.Count(cur, old); n != 1 {
		return "", fmt.Errorf("old text matched %d times", n)
	}
	return strings.Replace(cur, old, new, 1), nil
}

func (b *Brain) AppendMemory(text string) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	cur, err := b.memoryLocked()
	if err != nil {
		return false, err
	}
	next := joinLines(cur, text)
	if err := writeAtomic(b.memoryPath(), []byte(next)); err != nil {
		return false, err
	}
	return len(next) > MemoryCap, nil
}

func (b *Brain) ReplaceMemory(old, new string) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	cur, err := b.memoryLocked()
	if err != nil {
		return false, err
	}
	next, err := replaceOnce(cur, old, new)
	if err != nil {
		return false, err
	}
	if err := writeAtomic(b.memoryPath(), []byte(next)); err != nil {
		return false, err
	}
	return len(next) > MemoryCap, nil
}

func validSkillName(name string) bool {
	return skillNameRE.MatchString(name)
}

func validDescription(desc string) bool {
	if strings.ContainsAny(desc, "\r\n") {
		return false
	}
	return utf8.RuneCountInString(desc) <= maxDescription
}

func parseSkill(fileName, content string) (Skill, string, bool) {
	base := strings.TrimSuffix(fileName, ".md")
	if !validSkillName(base) {
		return Skill{}, "", false
	}
	content = normalizeNewlines(content)
	if !strings.HasPrefix(content, "---\n") {
		return Skill{}, "", false
	}
	rest := content[len("---\n"):]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return Skill{}, "", false
	}
	after := rest[end+len("\n---"):]
	if after != "" && !strings.HasPrefix(after, "\n") {
		return Skill{}, "", false
	}
	var name, desc string
	var haveName, haveDesc bool
	for _, line := range strings.Split(rest[:end], "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			return Skill{}, "", false
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "name":
			name = v
			haveName = true
		case "description":
			desc = v
			haveDesc = true
		default:
			return Skill{}, "", false
		}
	}
	if !haveName || !haveDesc || name != base || !validSkillName(name) || !validDescription(desc) {
		return Skill{}, "", false
	}
	return Skill{Name: name, Description: desc}, strings.TrimPrefix(after, "\n"), true
}

// docText is a file with name and description frontmatter, as parseSkill reads.
func docText(name, description, body string) string {
	return "---\nname: " + name + "\ndescription: " + description + "\n---\n" + body
}

// readDocs calls each with the readable files of a folder, by file name.
func readDocs(dir string, each func(s Skill, body string)) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		if s, body, ok := parseSkill(e.Name(), string(data)); ok {
			each(s, body)
		}
	}
	return nil
}

func (b *Brain) Skills() ([]Skill, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []Skill
	err := readDocs(b.skillsDir(), func(s Skill, _ string) { out = append(out, s) })
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, err
}

func (b *Brain) LoadSkill(name string) (string, error) {
	if !validSkillName(name) {
		return "", ErrInvalidSkillName
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	data, err := os.ReadFile(b.skillPath(name))
	if err != nil {
		return "", err
	}
	return normalizeNewlines(string(data)), nil
}

func (b *Brain) Skill(name string) (Skill, string, error) {
	if !validSkillName(name) {
		return Skill{}, "", ErrInvalidSkillName
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	data, err := os.ReadFile(b.skillPath(name))
	if err != nil {
		return Skill{}, "", err
	}
	s, body, ok := parseSkill(name+".md", string(data))
	if !ok {
		return Skill{}, "", ErrInvalidSkill
	}
	return s, body, nil
}

func (b *Brain) SaveSkill(name, description, body string) error {
	if !validSkillName(name) {
		return ErrInvalidSkillName
	}
	if !validDescription(description) {
		return ErrInvalidSkillDescription
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return writeAtomic(b.skillPath(name), []byte(docText(name, description, body)))
}

func (b *Brain) DeleteSkill(name string) error {
	if !validSkillName(name) {
		return ErrInvalidSkillName
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return os.Remove(b.skillPath(name))
}
