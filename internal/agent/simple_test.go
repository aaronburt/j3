package agent

import (
	"slices"
	"testing"
)

func TestSimpleCommand(t *testing.T) {
	for _, cmd := range []string{
		"pwd", "whoami", "uname -a", "date", "date -u +%F", "echo hello", "printf SMART_OK",
		"ls", "ls -la src", "cat src/main.go notes.txt", "wc -l a.txt", "head -n 20 a.txt", "tail -50 log.txt",
	} {
		if _, ok := simpleCommand(cmd); !ok {
			t.Errorf("expected %q to pass", cmd)
		}
	}
	for _, cmd := range []string{
		"", "  ", "ls; rm a", "ls && rm a", "ls | sh", "cat a > b", "echo $HOME", "echo `id`",
		"cat *", `cat "a"`, "cat ~/.profile", "cat /etc/passwd", "cat ../x", "cat a/../../x", "wc --files0-from=list",
		"tail -f log", "tail -qf log", "tail --follow log", "date -s 2000-01-01", "date 010100002000",
		"./ls", "/bin/ls", "A=1 ls", "rm a", "python3 x.py", "ls\nrm a",
	} {
		if _, ok := simpleCommand(cmd); ok {
			t.Errorf("expected %q to be rejected", cmd)
		}
	}
	if argv, _ := simpleCommand("ls  -la   src"); !slices.Equal(argv, []string{"ls", "-la", "src"}) {
		t.Errorf("argv = %q", argv)
	}
}
