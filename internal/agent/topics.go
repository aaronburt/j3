package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	topicsDirName = "memory"
	// TopicCap is a hard limit, so that memory_read always returns a topic whole.
	TopicCap = 8192
	// MaxTopics bounds the list in the prompt.
	MaxTopics = 60
)

var (
	ErrInvalidTopicName        = errors.New("invalid topic name: use lowercase letters, digits and hyphens, up to 64")
	ErrInvalidTopicDescription = errors.New("a topic needs a one-line description of up to 200 characters")
	ErrTopicFull               = errors.New("the topic would be over 8 KB: shorten it, or put this in another topic")
	ErrTooManyTopics           = fmt.Errorf("there are already %d topics: use one of them", MaxTopics)
	ErrTopicNotFound           = errors.New("no such memory topic")
)

// Topic is a memory file of its own. The prompt carries only its name and
// description; memory_read returns the rest.
type Topic struct {
	Name        string
	Description string
	Size        int // of the text, in bytes
}

func (b *Brain) topicsDir() string { return filepath.Join(b.Dir, topicsDirName) }
func (b *Brain) topicPath(name string) string {
	return filepath.Join(b.topicsDir(), name+".md")
}

func (b *Brain) topicsLocked() ([]Topic, error) {
	var out []Topic
	err := readDocs(b.topicsDir(), func(s Skill, body string) {
		out = append(out, Topic{Name: s.Name, Description: s.Description, Size: len(body)})
	})
	return out, err
}

func (b *Brain) Topics() ([]Topic, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.topicsLocked()
}

func (b *Brain) topicLocked(name string) (Topic, string, error) {
	if !validSkillName(name) {
		return Topic{}, "", ErrInvalidTopicName
	}
	data, err := os.ReadFile(b.topicPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return Topic{}, "", ErrTopicNotFound
	}
	if err != nil {
		return Topic{}, "", err
	}
	s, body, ok := parseSkill(name+".md", string(data))
	if !ok {
		return Topic{}, "", fmt.Errorf("memory topic %s is not readable", name)
	}
	return Topic{Name: s.Name, Description: s.Description, Size: len(body)}, body, nil
}

// Topic returns one topic and its text.
func (b *Brain) Topic(name string) (Topic, string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.topicLocked(name)
}

func (b *Brain) saveTopicLocked(name, description, body string) error {
	if !validSkillName(name) {
		return ErrInvalidTopicName
	}
	description = strings.TrimSpace(description)
	if description == "" || !validDescription(description) {
		return ErrInvalidTopicDescription
	}
	body = normalizeNewlines(body)
	if len(body) > TopicCap {
		return ErrTopicFull
	}
	if _, err := os.Stat(b.topicPath(name)); errors.Is(err, os.ErrNotExist) {
		have, err := b.topicsLocked()
		if err != nil {
			return err
		}
		if len(have) >= MaxTopics {
			return ErrTooManyTopics
		}
	}
	return writeAtomic(b.topicPath(name), []byte(docText(name, description, body)))
}

func (b *Brain) SaveTopic(name, description, body string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.saveTopicLocked(name, description, body)
}

func (b *Brain) DeleteTopic(name string) error {
	if !validSkillName(name) {
		return ErrInvalidTopicName
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	err := os.Remove(b.topicPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return ErrTopicNotFound
	}
	return err
}

// appendTopicLocked adds text to a topic, creating it if need be. An empty
// description keeps the one the topic has.
func (b *Brain) appendTopicLocked(name, description, text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("text must not be empty")
	}
	topic, body, err := b.topicLocked(name)
	if err != nil && !errors.Is(err, ErrTopicNotFound) {
		return err
	}
	if strings.TrimSpace(description) == "" {
		description = topic.Description
	}
	return b.saveTopicLocked(name, description, joinLines(body, text))
}

func (b *Brain) AppendTopic(name, description, text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.appendTopicLocked(name, description, text)
}

func (b *Brain) ReplaceTopic(name, old, new string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	topic, body, err := b.topicLocked(name)
	if err != nil {
		return err
	}
	next, err := replaceOnce(body, normalizeNewlines(old), new)
	if err != nil {
		return err
	}
	return b.saveTopicLocked(name, topic.Description, next)
}

// MoveMemory moves text out of MEMORY.md into a topic. The topic is written
// first, so a failure part way leaves the text in both places, never in neither.
func (b *Brain) MoveMemory(text, name, description string) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	cur, err := b.memoryLocked()
	if err != nil {
		return false, err
	}
	next, err := replaceOnce(cur, text, "")
	if err != nil {
		return false, err
	}
	if err := b.appendTopicLocked(name, description, strings.Trim(text, "\r\n")); err != nil {
		return false, err
	}
	if err := writeAtomic(b.memoryPath(), []byte(next)); err != nil {
		return false, err
	}
	return len(next) > MemoryCap, nil
}
