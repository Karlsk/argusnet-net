package bastion

import (
	"context"
	"fmt"
	"io"
	"net"
	"strconv"

	"golang.org/x/crypto/ssh"
)

type sshTerminal struct {
	name       string
	rows, cols int
	echo       uint32
}

type sshSetup struct {
	client  *ssh.Client
	session *ssh.Session
	stdin   io.WriteCloser
	stdout  io.Reader
}

// 每次拨号独占底层连接。AI 池和 WebSSH 只共用建连步骤。
func dialSSHSession(ctx context.Context, target DialTarget, term sshTerminal) (*sshSetup, error) {
	if target.Host == "" {
		return nil, fmt.Errorf("%w: empty ssh host", ErrSSHExecutionFailed)
	}
	port := target.Port
	if port <= 0 {
		port = 22
	}
	auth, err := buildSSHAuthMethods(target)
	if err != nil {
		return nil, err
	}
	addr := net.JoinHostPort(target.Host, strconv.Itoa(port))
	raw, err := (&net.Dialer{Timeout: defaultDialTimeout}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("%w: tcp dial %s: %w", ErrSSHExecutionFailed, addr, err)
	}
	config := &ssh.ClientConfig{
		Config:          huaweiCompatibleSSHConfig(),
		User:            target.Username,
		Auth:            auth,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec // 内网受控设备台账 IP 轮换场景，无 TOFU known_hosts 存储
	}
	setup := &sshSetup{}
	err = runSSHStage(ctx, raw, "ssh handshake", func() error {
		conn, chans, reqs, err := ssh.NewClientConn(raw, addr, config)
		if err != nil {
			return err
		}
		setup.client = ssh.NewClient(conn, chans, reqs)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := runSSHStage(ctx, raw, "ssh session", func() error { return setup.start(term) }); err != nil {
		return nil, err
	}
	return setup, nil
}

// NewClientConn 和 Session 的阻塞调用都不接收 ctx。每阶段独立限时，
// 取消时关闭原始连接以中断读写。交接前必须解除回调，避免误关已建立的会话。
func runSSHStage(ctx context.Context, raw net.Conn, stage string, run func() error) error {
	stageCtx, cancel := context.WithTimeout(ctx, defaultDialTimeout)
	defer cancel()
	closed := make(chan struct{})
	stop := context.AfterFunc(stageCtx, func() {
		_ = raw.Close() // 失败后不再复用，取消原因优先于重复关闭错误。
		close(closed)
	})
	err := run()
	if !stop() {
		<-closed // 关闭已开始，等待连接释放后再向调用方报告取消。
		return fmt.Errorf("%w: %s: %w", ErrSSHExecutionFailed, stage, stageCtx.Err())
	}
	if cause := stageCtx.Err(); cause != nil {
		err = cause
	}
	if err != nil {
		_ = raw.Close() // 握手失败时库自身也会关闭连接，保留原始错误。
		return fmt.Errorf("%w: %s: %w", ErrSSHExecutionFailed, stage, err)
	}
	return nil
}

func (s *sshSetup) start(term sshTerminal) error {
	session, err := s.client.NewSession()
	if err != nil {
		return fmt.Errorf("new ssh session: %w", err)
	}
	modes := ssh.TerminalModes{ssh.ECHO: term.echo, ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400}
	if err := session.RequestPty(term.name, term.rows, term.cols, modes); err != nil {
		return fmt.Errorf("request pty: %w", err)
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		return fmt.Errorf("stdin pipe: %w", err)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		return fmt.Errorf("stdout pipe: %w", err)
	}
	if err := session.Shell(); err != nil {
		return fmt.Errorf("start shell: %w", err)
	}
	s.session, s.stdin, s.stdout = session, stdin, stdout
	return nil
}
