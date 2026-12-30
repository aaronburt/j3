package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/store"
)

func TestMemoryTopicTools(t *testing.T) {
	ctx := context.Background()
	a := brainTestAgent(t)
	run := func(name, args, want string) {
		t.Helper()
		if got := a.RunTool(ctx, name, args, "/workspace"); got != want {
			t.Fatalf("%s %s: got %q, want %q", name, args, got, want)
		}
	}
	run("memory_append", `{"text":"Flies 3 May","topic":"japan-trip"}`, "error: "+ErrInvalidTopicDescription.Error())
	run("memory_append", `{"text":"Flies 3 May","topic":"../x","description":"d"}`, "error: "+ErrInvalidTopicName.Error())
	run("memory_append", `{"text":"Flies 3 May","topic":"japan-trip","description":"Plans for the Japan trip"}`, "appended to topic japan-trip")
	run("memory_append", `{"text":"Hotel in Kyoto","topic":"japan-trip"}`, "appended to topic japan-trip")
	run("memory_read", `{"topic":"japan-trip"}`, "Flies 3 May\nHotel in Kyoto")
	run("memory_replace", `{"old_text":"3 May","new_text":"4 May","topic":"japan-trip"}`, "replaced in topic japan-trip")
	run("memory_read", `{"topic":"japan-trip"}`, "Flies 4 May\nHotel in Kyoto")
	run("memory_read", `{}`, "")
	run("memory_read", `{"topic":"nope"}`, "error: "+ErrTopicNotFound.Error())
	run("memory_replace", `{"old_text":"a","new_text":"b","topic":"nope"}`, "error: "+ErrTopicNotFound.Error())

	got := a.system(ctx, store.Session{WorkingDir: "/workspace"})
	if !strings.Contains(got, "## Memory\n"+topicsNotice+"\n- japan-trip: Plans for the Japan trip") {
		t.Fatalf("topic not listed: %s", got)
	}
	if strings.Contains(got, "Kyoto") {
		t.Fatal("topic text is in the prompt")
	}
}

func TestMoveMemory(t *testing.T) {
	b := &Brain{Dir: t.TempDir()}
	if err := b.SetMemory("Likes tea\n- NAS is at 10.0.0.2\n- NAS runs ZFS\nIn London"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.MoveMemory("not there", "home-lab", "Home servers"); err == nil {
		t.Fatal("moved text that is not in memory")
	}
	if _, err := b.MoveMemory("Likes tea", "home-lab", ""); !errors.Is(err, ErrInvalidTopicDescription) {
		t.Fatalf("no description: %v", err)
	}
	if mem, _ := b.Memory(); !strings.Contains(mem, "Likes tea") {
		t.Fatalf("a refused move lost text: %q", mem)
	}
	if _, err := b.MoveMemory("- NAS is at 10.0.0.2\n- NAS runs ZFS\n", "home-lab", "Home servers"); err != nil {
		t.Fatal(err)
	}
	if mem, _ := b.Memory(); mem != "Likes tea\nIn London" {
		t.Fatalf("memory: %q", mem)
	}
	topic, body, err := b.Topic("home-lab")
	if err != nil || body != "- NAS is at 10.0.0.2\n- NAS runs ZFS" || topic.Description != "Home servers" {
		t.Fatalf("topic: %+v %q %v", topic, body, err)
	}
}

func TestTopicLimits(t *testing.T) {
	b := &Brain{Dir: t.TempDir()}
	if err := b.SaveTopic("full", "d", strings.Repeat("x", TopicCap)); err != nil {
		t.Fatal(err)
	}
	if err := b.AppendTopic("full", "", "y"); !errors.Is(err, ErrTopicFull) {
		t.Fatalf("over the cap: %v", err)
	}
	if _, body, _ := b.Topic("full"); len(body) != TopicCap {
		t.Fatalf("a refused write changed the topic: %d", len(body))
	}
	for i := 1; i < MaxTopics; i++ {
		if err := b.SaveTopic(fmt.Sprintf("t%d", i), "d", "x"); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.SaveTopic("one-more", "d", "x"); !errors.Is(err, ErrTooManyTopics) {
		t.Fatalf("too many: %v", err)
	}
	if err := b.AppendTopic("t1", "", "y"); err != nil {
		t.Fatalf("an existing topic when full: %v", err)
	}
	if err := b.DeleteTopic("t1"); err != nil {
		t.Fatal(err)
	}
	if err := b.DeleteTopic("t1"); !errors.Is(err, ErrTopicNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
	if err := os.WriteFile(b.topicPath("broken"), []byte("no frontmatter"), 0o600); err != nil {
		t.Fatal(err)
	}
	if topics, err := b.Topics(); err != nil || len(topics) != MaxTopics-1 {
		t.Fatalf("topics: %d %v", len(topics), err)
	}
}
