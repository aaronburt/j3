package sshx

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"net"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

type fixture struct {
	target Target
	addr   string
}

// startServer runs an in-process SSH server that accepts one client key and
// executes exec requests with sh.
func startServer(t *testing.T) fixture {
	t.Helper()
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostSigner, _ := ssh.NewSignerFromKey(hostPriv)
	clientPub, clientPriv, _ := ed25519.GenerateKey(rand.Reader)
	clientSSHPub, _ := ssh.NewPublicKey(clientPub)
	block, err := ssh.MarshalPrivateKey(clientPriv, "")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if string(k.Marshal()) == string(clientSSHPub.Marshal()) {
			return nil, nil
		}
		return nil, errAuth
	}}
	cfg.AddHostKey(hostSigner)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(c, cfg)
		}
	}()
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	var port int
	for _, ch := range portStr {
		port = port*10 + int(ch-'0')
	}
	return fixture{addr: ln.Addr().String(), target: Target{
		Name: "t", Host: host, Port: port, User: "u",
		PrivateKey: string(pem.EncodeToMemory(block)),
		HostKey:    strings.TrimSpace(string(ssh.MarshalAuthorizedKey(hostSigner.PublicKey()))),
	}}
}

type authErr struct{}

func (authErr) Error() string { return "denied" }

var errAuth = authErr{}

func serve(c net.Conn, cfg *ssh.ServerConfig) {
	sc, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	defer sc.Close()
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		ch, creqs, err := nc.Accept()
		if err != nil {
			continue
		}
		go func() {
			for r := range creqs {
				if r.Type != "exec" {
					r.Reply(false, nil)
					continue
				}
				r.Reply(true, nil)
				n := binary.BigEndian.Uint32(r.Payload)
				cmd := exec.Command("sh", "-c", string(r.Payload[4:4+n]))
				cmd.Stdout, cmd.Stderr = ch, ch.Stderr()
				// Own process group, as with a real sshd session, so the
				// timeout cleanup kills only this command.
				cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
				status := uint32(0)
				if err := cmd.Run(); err != nil {
					status = 1
					if ee, ok := err.(*exec.ExitError); ok {
						status = uint32(ee.ExitCode())
					}
				}
				ch.SendRequest("exit-status", false, ssh.Marshal(struct{ S uint32 }{status}))
				ch.Close()
				return
			}
		}()
	}
}

func TestRun(t *testing.T) {
	f := startServer(t)
	res, err := Run(context.Background(), f.target, "echo hello; echo oops >&2; exit 3", 10)
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != "hello\n" || strings.TrimSpace(res.Stderr) != "oops" || res.ExitCode != 3 || res.TimedOut {
		t.Fatalf("unexpected result %+v", res)
	}
}

func TestRunQuotesAndTimeout(t *testing.T) {
	f := startServer(t)
	res, err := Run(context.Background(), f.target, `printf '%s' "it's"`, 10)
	if err != nil || res.Stdout != "it's" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	start := time.Now()
	res, err = Run(context.Background(), f.target, "sleep 30", 1)
	if err != nil || !res.TimedOut {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("timeout was not enforced")
	}
}

func TestRunCapsOutput(t *testing.T) {
	f := startServer(t)
	res, err := Run(context.Background(), f.target, "head -c 2000000 /dev/zero | tr '\\0' a", 20)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || len(res.Stdout) != MaxOutput {
		t.Fatalf("truncated=%v len=%d", res.Truncated, len(res.Stdout))
	}
}

func TestRunRejectsWrongHostKey(t *testing.T) {
	f := startServer(t)
	other := startServer(t)
	f.target.HostKey = other.target.HostKey
	if _, err := Run(context.Background(), f.target, "echo hi", 5); err == nil {
		t.Fatal("expected host key mismatch to fail")
	}
}

func TestRunRejectsWrongClientKey(t *testing.T) {
	f := startServer(t)
	other := startServer(t)
	f.target.PrivateKey = other.target.PrivateKey
	if _, err := Run(context.Background(), f.target, "echo hi", 5); err == nil {
		t.Fatal("expected auth failure")
	}
}

func TestScanHostKey(t *testing.T) {
	f := startServer(t)
	key, fp, err := ScanHostKey(context.Background(), f.target.Host, f.target.Port)
	if err != nil {
		t.Fatal(err)
	}
	if key != f.target.HostKey || fp != Fingerprint(f.target.HostKey) || !strings.HasPrefix(fp, "SHA256:") {
		t.Fatalf("key=%q fp=%q", key, fp)
	}
}

func TestValidate(t *testing.T) {
	f := startServer(t)
	if err := Validate(f.target); err != nil {
		t.Fatal(err)
	}
	for _, mut := range []func(*Target){
		func(x *Target) { x.Name = "" },
		func(x *Target) { x.Host = "a b" },
		func(x *Target) { x.User = "" },
		func(x *Target) { x.Port = 70000 },
		func(x *Target) { x.PrivateKey = "nope" },
		func(x *Target) { x.HostKey = "nope" },
	} {
		x := f.target
		mut(&x)
		if Validate(x) == nil {
			t.Fatalf("expected %+v to be invalid", x)
		}
	}
}
