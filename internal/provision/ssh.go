package provision

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

type sshRemote struct {
	client      *ssh.Client
	fingerprint string
}

func defaultOpenRemote(ctx context.Context, cfg *Config) (remoteRunner, error) {
	host, port, err := splitHostPortDefault(cfg.ServerAddr, cfg.SSHPort)
	if err != nil {
		return nil, err
	}
	if port == 0 {
		port = cfg.SSHPort
	}
	if port == 0 {
		port = defaultSSHPort
	}
	knownHosts, err := knownhosts.New(cfg.KnownHostsPath)
	if err != nil {
		return nil, fmt.Errorf("load known_hosts: %w", err)
	}
	auth, cleanup, err := sshAuthMethods(cfg)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	var fingerprint string
	hostKeyCallback := func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		fp := ssh.FingerprintSHA256(key)
		if err := knownHosts(hostname, remote, key); err != nil {
			if errors.Is(err, &knownhosts.KeyError{}) {
				var keyErr *knownhosts.KeyError
				if errors.As(err, &keyErr) && len(keyErr.Want) > 0 {
					return fmt.Errorf("SSH host key mismatch for %s: got %s, expected %s; refusing to continue", hostname, fp, keyErr.Want[0].Key.Type())
				}
			}
			return fmt.Errorf("SSH host key rejected for %s (%s): %w; add only a verified key to known_hosts", hostname, fp, err)
		}
		fingerprint = fp
		return nil
	}
	clientCfg := &ssh.ClientConfig{
		User:            cfg.SSHUser,
		Auth:            auth,
		HostKeyCallback: hostKeyCallback,
		Timeout:         20 * time.Second,
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := &net.Dialer{Timeout: 20 * time.Second, KeepAlive: 20 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("dial ssh %s: %w", addr, err)
	}
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, addr, clientCfg)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("ssh handshake %s: %w", addr, err)
	}
	return &sshRemote{client: ssh.NewClient(sshConn, chans, reqs), fingerprint: fingerprint}, nil
}

func sshAuthMethods(cfg *Config) ([]ssh.AuthMethod, func(), error) {
	if cfg.SSHKeyPath != "" {
		data, err := os.ReadFile(cfg.SSHKeyPath)
		if err != nil {
			return nil, func() {}, fmt.Errorf("read ssh key: %w", err)
		}
		signer, err := ssh.ParsePrivateKey(data)
		if err != nil {
			return nil, func() {}, fmt.Errorf("parse ssh key %s: %w", cfg.SSHKeyPath, err)
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, func() {}, nil
	}
	var methods []ssh.AuthMethod
	var closers []func()
	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
		conn, err := net.Dial("unix", sock)
		if err == nil {
			ag := agent.NewClient(conn)
			methods = append(methods, ssh.PublicKeysCallback(ag.Signers))
			closers = append(closers, func() { conn.Close() })
		}
	}
	home, _ := os.UserHomeDir()
	if home != "" {
		for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
			p := filepath.Join(home, ".ssh", name)
			data, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			signer, err := ssh.ParsePrivateKey(data)
			if err != nil {
				continue
			}
			methods = append(methods, ssh.PublicKeys(signer))
		}
	}
	if len(methods) == 0 {
		return nil, func() {}, errors.New("no SSH private key provided and no usable default/agent key found")
	}
	return methods, func() {
		for _, fn := range closers {
			fn()
		}
	}, nil
}

func (r *sshRemote) HostKeyFingerprint() string { return r.fingerprint }

func (r *sshRemote) Close() error {
	if r.client != nil {
		return r.client.Close()
	}
	return nil
}

func (r *sshRemote) exec(ctx context.Context, command string, stdin []byte) ([]byte, []byte, error) {
	session, err := r.client.NewSession()
	if err != nil {
		return nil, nil, err
	}
	defer session.Close()
	var out, errBuf bytes.Buffer
	session.Stdout = &out
	session.Stderr = &errBuf
	if stdin != nil {
		session.Stdin = bytes.NewReader(stdin)
	}
	done := make(chan error, 1)
	go func() { done <- session.Run(command) }()
	select {
	case <-ctx.Done():
		session.Close()
		return out.Bytes(), errBuf.Bytes(), ctx.Err()
	case err := <-done:
		return out.Bytes(), errBuf.Bytes(), err
	}
}

func (r *sshRemote) Run(ctx context.Context, script string) (string, string, error) {
	out, errOut, err := r.exec(ctx, "sh -eu -s", []byte(script))
	return string(out), string(errOut), err
}

func (r *sshRemote) RunInput(ctx context.Context, script string, input []byte) ([]byte, string, error) {
	out, errOut, err := r.exec(ctx, "sh -eu -c "+shellQuote(script), input)
	return out, string(errOut), err
}

func (r *sshRemote) WriteFile(ctx context.Context, path string, data []byte, mode uint32) error {
	dir := filepathPosixDir(path)
	tmp := path + ".tmp-openflux-relay"
	script := fmt.Sprintf("umask 077; mkdir -p %s; cat > %s; chmod %o %s; mv -f %s %s", shellQuote(dir), shellQuote(tmp), mode, shellQuote(tmp), shellQuote(tmp), shellQuote(path))
	_, errOut, err := r.RunInput(ctx, script, data)
	if err != nil {
		return fmt.Errorf("write %s: %w: %s", path, err, strings.TrimSpace(errOut))
	}
	return nil
}

func (r *sshRemote) ReadFile(ctx context.Context, path string) ([]byte, error) {
	out, errOut, err := r.exec(ctx, "cat -- "+shellQuote(path), nil)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w: %s", path, err, strings.TrimSpace(string(errOut)))
	}
	return out, nil
}

func filepathPosixDir(path string) string {
	if i := strings.LastIndex(path, "/"); i > 0 {
		return path[:i]
	}
	return "/"
}
