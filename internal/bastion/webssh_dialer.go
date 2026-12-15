package bastion

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/pkg/crypto"
	"gitlab.com/pml/network-digital-twin/pkg/utils"
)

// InteractiveShell 抽象面向人类 WebSSH 终端的独立直连交互式 PTY Shell。
// 与 AI 专属 sshPool 100% 物理隔离，会话结束立即 Close() 释放目标设备 VTY。
type InteractiveShell interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	WindowChange(rows, cols int) error
	Close() error
}

// InteractiveDialer 抽象按需独立直连目标设备并申请交互式 PTY Shell 的拨号器。
type InteractiveDialer interface {
	DialInteractive(ctx context.Context, target DialTarget, cols, rows int) (InteractiveShell, error)
}

type defaultInteractiveDialer struct{}

// NewDefaultInteractiveDialer 返回基于 golang.org/x/crypto/ssh 的独立直连交互式 PTY 拨号器。
func NewDefaultInteractiveDialer() InteractiveDialer {
	return &defaultInteractiveDialer{}
}

func (d *defaultInteractiveDialer) DialInteractive(ctx context.Context, target DialTarget, cols, rows int) (InteractiveShell, error) {
	if target.Host == "" {
		return nil, fmt.Errorf("%w: empty ssh host", ErrSSHExecutionFailed)
	}
	port := target.Port
	if port <= 0 {
		port = 22
	}
	if cols <= 0 {
		cols = 120
	}
	if rows <= 0 {
		rows = 36
	}

	authMethods, err := buildSSHAuthMethods(target)
	if err != nil {
		return nil, err
	}

	dialTimeout := defaultDialTimeout
	if deadline, ok := ctx.Deadline(); ok {
		if rem := time.Until(deadline); rem > 0 && rem < dialTimeout {
			dialTimeout = rem
		}
	}

	addr := net.JoinHostPort(target.Host, strconv.Itoa(port))
	rawConn, err := (&net.Dialer{Timeout: dialTimeout}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("%w: tcp dial %s: %w", ErrSSHExecutionFailed, addr, err)
	}

	sshCfg := &ssh.ClientConfig{
		Config:          huaweiCompatibleSSHConfig(),
		User:            target.Username,
		Auth:            authMethods,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec // 内网受控设备台账 IP 轮换场景，无 TOFU known_hosts 存储
		Timeout:         dialTimeout,
	}

	c, chans, reqs, err := ssh.NewClientConn(rawConn, addr, sshCfg)
	if err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("%w: ssh handshake %s: %w", ErrSSHExecutionFailed, addr, err)
	}
	client := ssh.NewClient(c, chans, reqs)

	session, err := client.NewSession()
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("%w: new ssh session: %w", ErrSSHExecutionFailed, err)
	}

	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := session.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		_ = session.Close()
		_ = client.Close()
		return nil, fmt.Errorf("%w: request pty: %w", ErrSSHExecutionFailed, err)
	}

	stdin, err := session.StdinPipe()
	if err != nil {
		_ = session.Close()
		_ = client.Close()
		return nil, fmt.Errorf("%w: stdin pipe: %w", ErrSSHExecutionFailed, err)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		_ = session.Close()
		_ = client.Close()
		return nil, fmt.Errorf("%w: stdout pipe: %w", ErrSSHExecutionFailed, err)
	}

	if err := session.Shell(); err != nil {
		_ = session.Close()
		_ = client.Close()
		return nil, fmt.Errorf("%w: start shell: %w", ErrSSHExecutionFailed, err)
	}

	return &directInteractiveShell{
		client:  client,
		session: session,
		stdin:   stdin,
		stdout:  stdout,
	}, nil
}

type directInteractiveShell struct {
	client    *ssh.Client
	session   *ssh.Session
	stdin     io.WriteCloser
	stdout    io.Reader
	closeOnce sync.Once
}

func (s *directInteractiveShell) Read(p []byte) (int, error) {
	return s.stdout.Read(p)
}

func (s *directInteractiveShell) Write(p []byte) (int, error) {
	return s.stdin.Write(p)
}

func (s *directInteractiveShell) WindowChange(rows, cols int) error {
	if rows <= 0 || cols <= 0 {
		return nil
	}
	return s.session.WindowChange(rows, cols)
}

func (s *directInteractiveShell) Close() error {
	var err error
	s.closeOnce.Do(func() {
		if s.stdin != nil {
			_ = s.stdin.Close()
		}
		if s.session != nil {
			_ = s.session.Close()
		}
		if s.client != nil {
			err = s.client.Close()
		}
	})
	return err
}

// ResolveWebSSHTarget 解析人类 WebSSH 会话的目标管理 IP 与解密后的 SSH 凭据。
// 与 AI 只读网关不同，人工交互终端允许使用 READ_ONLY 或 READ_WRITE 凭据执行排障/修复操作，
// 且 mgmt_ip_override 优先级高于图库 Device.management_ip。
func ResolveWebSSHTarget(
	ctx context.Context,
	repo repository.BastionRepository,
	locator DeviceLocator,
	aesKey []byte,
	deviceUID string,
) (DialTarget, string, error) {
	uid := utils.NormalizeDeviceUID(deviceUID)
	if uid == "" {
		return DialTarget{}, "", fmt.Errorf("%w: empty device_uid", ErrDeviceOrIPNotFound)
	}
	if repo == nil {
		return DialTarget{}, "", fmt.Errorf("%w: bastion repository not configured", ErrCredentialNotFound)
	}

	ext, err := repo.GetDeviceExtAttr(ctx, uid)
	if err != nil {
		if errors.Is(err, repository.ErrDeviceExtAttrNotFound) {
			return DialTarget{}, "", fmt.Errorf("%w: device %q has no ssh credential bound", ErrCredentialNotFound, uid)
		}
		return DialTarget{}, "", fmt.Errorf("%w: load device ext attr: %w", ErrSSHExecutionFailed, err)
	}
	if ext.SSHCredentialID == nil || *ext.SSHCredentialID <= 0 {
		return DialTarget{}, "", fmt.Errorf("%w: device %q has no ssh credential bound", ErrCredentialNotFound, uid)
	}

	cred, err := repo.GetCredential(ctx, *ext.SSHCredentialID)
	if err != nil {
		if errors.Is(err, repository.ErrBastionCredentialNotFound) {
			return DialTarget{}, "", fmt.Errorf("%w: credential id=%d", ErrCredentialNotFound, *ext.SSHCredentialID)
		}
		return DialTarget{}, "", fmt.Errorf("%w: load credential: %w", ErrSSHExecutionFailed, err)
	}

	hostname := uid
	var mgmtIP string
	if locator != nil {
		if h, ip, locErr := locator.ResolveDevice(ctx, uid); locErr == nil {
			if h != "" {
				hostname = h
			}
			mgmtIP = ip
		}
	}
	if override := strings.TrimSpace(ext.MgmtIPOverride); override != "" {
		mgmtIP = override
	}
	if mgmtIP == "" {
		return DialTarget{}, hostname, fmt.Errorf("%w: device %q has no management_ip", ErrDeviceOrIPNotFound, uid)
	}

	plainSecret, err := crypto.DecryptAESGCM(aesKey, cred.EncryptedSecret)
	if err != nil {
		return DialTarget{Host: mgmtIP}, hostname, fmt.Errorf("%w: decrypt credential: %w", ErrSSHExecutionFailed, err)
	}

	target := DialTarget{
		Host:     mgmtIP,
		Port:     cred.SSHPort,
		Username: cred.Username,
		AuthType: cred.AuthType,
		Secret:   plainSecret,
		CredSig:  ComputeCredSignature(mgmtIP, cred.SSHPort, cred.Username, cred.AuthType, cred.EncryptedSecret),
	}
	return target, hostname, nil
}
