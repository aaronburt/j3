package agent

import (
	"regexp"
	"strings"
)

// simpleChars is every character a basic command may hold. Anything a shell
// would act on (quotes, globs, pipes, redirects, variables, ~, newlines) is
// left out, so splitting on spaces gives exactly the words the command means.
var simpleChars = regexp.MustCompile(`^[A-Za-z0-9 ._/,:=+%@-]+$`)

var (
	lineFlag = regexp.MustCompile(`^(-q|-[nc][0-9]*|-[0-9]+)$`)
	dateFlag = regexp.MustCompile(`^(\+.*|-u|-I|-R|--iso-8601|--rfc-3339=seconds)$`)
)

// simpleCommand reports whether command is basic enough to approve without a
// model, and returns its words. The caller runs those words without a shell.
// It only reads the text: the workspace's root user can still replace the
// programs themselves, so the sandbox remains the boundary.
func simpleCommand(command string) ([]string, bool) {
	if !simpleChars.MatchString(command) {
		return nil, false
	}
	argv := strings.Fields(command)
	if len(argv) == 0 {
		return nil, false
	}
	args := argv[1:]
	ok := false
	switch argv[0] {
	case "echo", "printf":
		ok = true
	case "pwd", "whoami", "uname":
		ok = every(args, func(a string) bool { return strings.HasPrefix(a, "-") })
	case "date":
		// A bare argument or -s would set the clock.
		ok = every(args, dateFlag.MatchString)
	case "ls", "cat", "wc":
		ok = every(args, relativeArg)
	case "head", "tail":
		// Only line and byte counts: tail -f would never end.
		ok = every(args, func(a string) bool {
			return relativeArg(a) && (!strings.HasPrefix(a, "-") || lineFlag.MatchString(a))
		})
	}
	if !ok {
		return nil, false
	}
	return argv, true
}

// relativeArg rejects arguments that name something above or outside the
// working directory, including one tucked into a flag's value.
func relativeArg(a string) bool {
	if strings.HasPrefix(a, "-") {
		return !strings.ContainsAny(a, "/=")
	}
	return !strings.HasPrefix(a, "/") && a != ".." && !strings.HasPrefix(a, "../") &&
		!strings.HasSuffix(a, "/..") && !strings.Contains(a, "/../")
}

func every(args []string, ok func(string) bool) bool {
	for _, a := range args {
		if !ok(a) {
			return false
		}
	}
	return true
}
