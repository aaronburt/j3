// Package sshx runs one command on a trusted SSH host for the agent. Private
// keys live in core only. Everything the remote host returns is untrusted, so
// output and time are capped. Server identities are pinned.
package sshx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
)

const (
	DefaultTimeout = 60
	MaxTimeout     = 600
	MaxOutput      = 1 << 20
	dialTimeout    = 15 * time.Second
)

type Target struct {
	Name       string
	Host       string
	Port       int
	User       string
	PrivateKey string
	HostKey    string // authorized_keys format public key
}

type Result struct {
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	ExitCode  int    `json:"exit_code"`
	Truncated bool   `json:"truncated"`
	TimedOut  bool   `json:"timed_out"`
}

// Validate checks a target without connecting.
func Validate(t Target) error {
	switch {
	case t.Name == "":
		return errors.New("name is required")
	case t.Host == "" || strings.ContainsAny(t.Host, " \t\r\n/@"):
		return errors.New("host is invalid")
	case t.User == "" || strings.ContainsAny(t.User, " \t\r\n"):
		return errors.New("user is invalid")
	case t.Port < 0 || t.Port > 65535:
		return errors.New("port is invalid")
	}
	if _, err := ssh.ParsePrivateKey([]byte(t.PrivateKey)); err != nil {
		return fmt.Errorf("invalid private key: %w", err)
	}
	if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(t.HostKey)); err != nil {
		return fmt.Errorf("invalid host key: %w", err)
	}
	return nil
}

func addr(t Target) string {
	port := t.Port
	if port == 0 {
		port = 22
	}
	return net.JoinHostPort(t.Host, strconv.Itoa(port))
}

func hostKeyAlgorithms(k ssh.PublicKey) []string {
	if k.Type() == ssh.KeyAlgoRSA {
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}
	}
	return []string{k.Type()}
}

// ScanHostKey connects without authenticating and returns the server's host
// key in authorized_keys format plus its SHA256 fingerprint. The caller must
// have the user confirm the fingerprint before pinning it.
func ScanHostKey(ctx context.Context, host string, port int) (string, string, error) {
	if port == 0 {
		port = 22
	}
	a := net.JoinHostPort(host, strconv.Itoa(port))
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", a)
	if err != nil {
		return "", "", err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	var got ssh.PublicKey
	cc := &ssh.ClientConfig{
		User: "jammy-scan",
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			got = k
			return errors.New("scan complete")
		},
		Timeout: dialTimeout,
	}
	_, _, _, _ = ssh.NewClientConn(conn, a, cc)
	if got == nil {
		return "", "", errors.New("could not read host key")
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(got))), ssh.FingerprintSHA256(got), nil
}

type capBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	truncated bool
	wantPID   bool
	pidDone   bool
	head      []byte
	pid       int
}

func (c *capBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := len(p)
	if c.wantPID && !c.pidDone {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			if len(c.head)+len(p) > 64 {
				c.pidDone = true
				c.buf.Write(c.head)
				c.head = nil
			} else {
				c.head = append(c.head, p...)
				return n, nil
			}
		} else {
			c.head = append(c.head, p[:i]...)
			c.pidDone = true
			if pid, err := strconv.Atoi(string(c.head)); err == nil && pid > 0 {
				c.pid = pid
			} else {
				c.buf.Write(c.head)
				c.buf.WriteByte('\n')
			}
			c.head = nil
			p = p[i+1:]
		}
	}
	if room := MaxOutput - c.buf.Len(); len(p) > room {
		c.truncated = true
		p = p[:max(room, 0)]
	}
	c.buf.Write(p)
	return n, nil
}

func (c *capBuffer) snapshot() ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := bytes.Clone(c.buf.Bytes())
	if c.wantPID && !c.pidDone {
		b = append(b, c.head...)
	}
	return b, c.truncated
}

func (c *capBuffer) groupID() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pid
}

func trimPartialRune(b []byte) []byte {
	for range utf8.UTFMax {
		if r, size := utf8.DecodeLastRune(b); r == utf8.RuneError && size <= 1 && len(b) > 0 {
			b = b[:len(b)-1]
			continue
		}
		break
	}
	return b
}

// The wrapper reports the process group id on stderr, then execs the user's
// login shell so a timeout can kill the whole group on the remote host.
const wrapperScript = `if [ -r /proc/$$/stat ]; then read -r _ _ _ _ g _ </proc/$$/stat; else g=$$; fi; echo $g >&2; exec "${SHELL:-sh}" -c "$1"`

func wrapCommand(command string) string {
	return `sh -c '` + wrapperScript + `' sh '` + strings.ReplaceAll(command, `'`, `'\''`) + `'`
}

func killGroup(client *ssh.Client, pid int) {
	sess, err := client.NewSession()
	if err != nil {
		return
	}
	defer sess.Close()
	done := make(chan struct{})
	go func() {
		_ = sess.Run(fmt.Sprintf("kill -s KILL -- -%d", pid))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
	}
}

// Run executes command on the target. A command that exceeds timeoutSec is
// reported with TimedOut set, not as an error.
func Run(ctx context.Context, t Target, command string, timeoutSec int) (Result, error) {
	if timeoutSec <= 0 {
		timeoutSec = DefaultTimeout
	}
	timeoutSec = min(timeoutSec, MaxTimeout)
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	signer, err := ssh.ParsePrivateKey([]byte(t.PrivateKey))
	if err != nil {
		return Result{}, fmt.Errorf("host %q: parsing key: %w", t.Name, err)
	}
	hostKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(t.HostKey))
	if err != nil {
		return Result{}, fmt.Errorf("host %q: parsing host key: %w", t.Name, err)
	}
	cc := &ssh.ClientConfig{
		User:              t.User,
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback:   ssh.FixedHostKey(hostKey),
		HostKeyAlgorithms: hostKeyAlgorithms(hostKey),
		Timeout:           dialTimeout,
	}
	a := addr(t)
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", a)
	if err != nil {
		return Result{}, fmt.Errorf("host %q: connect: %w", t.Name, err)
	}
	defer conn.Close()
	connected := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			conn.Close()
		case <-connected:
		}
	}()
	sc, chans, reqs, err := ssh.NewClientConn(conn, a, cc)
	close(connected)
	if err != nil {
		return Result{}, fmt.Errorf("host %q: ssh handshake: %w", t.Name, err)
	}
	client := ssh.NewClient(sc, chans, reqs)
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		return Result{}, fmt.Errorf("host %q: session: %w", t.Name, err)
	}
	defer sess.Close()

	var stdout capBuffer
	stderr := capBuffer{wantPID: true}
	sess.Stdout, sess.Stderr = &stdout, &stderr
	done := make(chan error, 1)
	go func() { done <- sess.Run(wrapCommand(command)) }()

	var runErr error
	select {
	case runErr = <-done:
	case <-ctx.Done():
		if pid := stderr.groupID(); pid > 0 {
			killGroup(client, pid)
		}
		client.Close()
		runErr = <-done
	}

	out, outTrunc := stdout.snapshot()
	errOut, errTrunc := stderr.snapshot()
	if outTrunc {
		out = trimPartialRune(out)
	}
	if errTrunc {
		errOut = trimPartialRune(errOut)
	}
	res := Result{
		Stdout:    strings.ToValidUTF8(string(out), "\ufffd"),
		Stderr:    strings.ToValidUTF8(string(errOut), "\ufffd"),
		Truncated: outTrunc || errTrunc,
		TimedOut:  errors.Is(ctx.Err(), context.DeadlineExceeded),
	}
	var exitErr *ssh.ExitError
	switch {
	case runErr == nil:
	case errors.As(runErr, &exitErr):
		res.ExitCode = exitErr.ExitStatus()
	case ctx.Err() != nil:
		res.ExitCode = -1
	default:
		return res, fmt.Errorf("host %q: %w", t.Name, runErr)
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return res, fmt.Errorf("host %q: cancelled", t.Name)
	}
	return res, nil
}

// Fingerprint returns the SHA256 fingerprint of an authorized_keys-format key,
// or "" if it does not parse.
func Fingerprint(authorizedKey string) string {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(authorizedKey))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(k)
}
