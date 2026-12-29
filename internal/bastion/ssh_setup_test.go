package bastion

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"
)

// stallSSH deliberately withholds exactly one response and waits for peer shutdown.
func stallSSH(raw net.Conn, cfg *ssh.ServerConfig, stage string, ready chan<- struct{}) error {
	if stage == "banner" {
		close(ready)
		_, err := io.Copy(io.Discard, raw)
		return err
	}
	conn, channels, requests, err := ssh.NewServerConn(raw, cfg)
	if err != nil {
		return err
	}
	defer conn.Close()
	go ssh.DiscardRequests(requests)
	pending, ok := <-channels
	if !ok {
		return io.ErrUnexpectedEOF
	}
	if stage == "session" {
		close(ready)
		return conn.Wait()
	}
	_, reqs, err := pending.Accept()
	if err != nil {
		return err
	}
	for r := range reqs {
		if r.Type == stage {
			close(ready)
			return conn.Wait()
		}
		if err := r.Reply(true, nil); err != nil {
			return err
		}
	}
	return io.ErrUnexpectedEOF
}

func stalledSSHServer(t *testing.T, stage string) (DialTarget, <-chan struct{}, <-chan error) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ready, done := make(chan struct{}), make(chan error, 1)
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop); ln.Close() })
	go func() {
		raw, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		defer raw.Close()
		go func() { <-stop; raw.Close() }()
		done <- stallSSH(raw, cfg, stage, ready)
	}()
	return DialTarget{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, Username: "test"}, ready, done
}

func TestSSHSetup(t *testing.T) {
	for _, path := range []string{"pool", "web"} {
		for _, stage := range []string{"banner", "session", "pty-req", "shell"} {
			for _, mode := range []string{"deadline", "cancel"} {
				t.Run(path+"/"+stage+"/"+mode, func(t *testing.T) {
					checkSSHStall(t, path, stage, mode)
				})
			}
		}
	}
}

func checkSSHStall(t *testing.T, path, stage, mode string) {
	t.Helper()
	target, ready, done := stalledSSHServer(t, stage)
	pool := newSSHPool(NewDefaultSSHDialer(), time.Minute)
	t.Cleanup(func() { pool.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	want := context.Canceled
	if mode == "deadline" {
		var expire context.CancelFunc
		ctx, expire = context.WithTimeout(ctx, 400*time.Millisecond)
		defer expire()
		want = context.DeadlineExceeded
	}
	result := trySSHDial(ctx, path, target, pool)
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("server failed before stall: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("stage not reached")
	}
	if mode == "cancel" {
		cancel()
	}
	select {
	case err := <-result:
		if !errors.Is(err, want) || !errors.Is(err, ErrSSHExecutionFailed) {
			t.Fatalf("wanted %v and SSH execution failure, got %v", want, err)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("SSH setup blocked after caller cancellation")
	}
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, io.EOF) {
			t.Fatalf("server shutdown: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("connection left open")
	}
	if stage == "shell" {
		checkNextSSH(t, path, pool)
	}
}

func checkNextSSH(t *testing.T, path string, pool *sshPool) {
	t.Helper()
	secret := rand.Text()
	host, port, cleanup := startMockHuaweiSSHServer(t, secret, nil)
	defer cleanup()
	target := DialTarget{Host: host, Port: port, Username: "test", Secret: secret}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if path == "pool" {
		out, _, err := pool.Exec(ctx, "device", target, "display version", maxStreamReadBytes)
		if err != nil || !strings.Contains(out, "Version") {
			t.Fatalf("pool unusable after timeout: %v", err)
		}
		return
	}
	shell, err := NewDefaultInteractiveDialer().DialInteractive(ctx, target, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer shell.Close()
	cancel() // Setup context must not close an established terminal.
	result := make(chan error, 1)
	go func() {
		if _, err := io.WriteString(shell, "display version\n"); err != nil {
			result <- err
			return
		}
		scanner := bufio.NewScanner(shell)
		for scanner.Scan() {
			if strings.Contains(scanner.Text(), "Version") {
				result <- nil
				return
			}
		}
		result <- io.ErrUnexpectedEOF
	}()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("established terminal unusable")
	}
}

func trySSHDial(ctx context.Context, path string, target DialTarget, pool *sshPool) <-chan error {
	result := make(chan error, 1)
	go func() {
		if path == "pool" {
			_, _, err := pool.Exec(ctx, "device", target, "display version", maxStreamReadBytes)
			result <- err
			return
		}
		shell, err := NewDefaultInteractiveDialer().DialInteractive(ctx, target, 100, 30)
		if shell != nil {
			shell.Close()
		}
		result <- err
	}()
	return result
}

func TestSSHStageBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		raw, peer := net.Pipe()
		defer peer.Close()
		defer raw.Close()
		ctx := t.Context()
		if err := runSSHStage(ctx, raw, "handshake", func() error { time.Sleep(9 * time.Second); return nil }); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		guard := time.AfterFunc(12*time.Second, func() { peer.Close() })
		defer guard.Stop()
		err := runSSHStage(ctx, raw, "session", func() error { _, err := raw.Read(make([]byte, 1)); return err })
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 10*time.Second {
			t.Fatalf("stage budget: got %v after %v", err, time.Since(start))
		}
	})
}

func TestSSHStageCanceledAtHandoff(t *testing.T) {
	raw, peer := net.Pipe()
	defer raw.Close()
	defer peer.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := runSSHStage(ctx, raw, "session", func() error { cancel(); return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled handoff: %v", err)
	}
	peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := peer.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("connection not closed: %v", err)
	}
}
