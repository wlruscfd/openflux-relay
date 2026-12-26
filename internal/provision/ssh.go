package provision

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"path"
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
			var keyErr *knownhosts.KeyError
			if errors.As(err, &keyErr) && len(keyErr.Want) > 0 {
				expected := keyErr.Want[0].Key
				return fmt.Errorf("SSH host key mismatch for %s: got %s (%s), expected %s (%s); refusing to continue", hostname, key.Type(), fp, expected.Type(), ssh.FingerprintSHA256(expected))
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
	if algos := knownHostKeyAlgorithms(cfg.KnownHostsPath, addr); len(algos) > 0 {
		clientCfg.HostKeyAlgorithms = algos
	}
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

func knownHostKeyAlgorithms(knownHostsPath, addr string) []string {
	data, err := os.ReadFile(knownHostsPath)
	if err != nil {
		return nil
	}
	host := addr
	port := "22"
	if h, p, err := net.SplitHostPort(addr); err == nil {
		host, port = h, p
	}
	normalized := host
	if port != "22" {
		normalized = "[" + host + "]:" + port
	}
	candidates := []string{normalized}
	if normalized != host {
		candidates = append(candidates, host)
	}
	seen := map[string]bool{}
	var algos []string
	add := func(a ...string) {
		for _, x := range a {
			if x != "" && !seen[x] {
				seen[x] = true
				algos = append(algos, x)
			}
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		if !knownHostsPatternMatches(fields[0], candidates) {
			continue
		}
		switch fields[1] {
		case ssh.KeyAlgoED25519:
			add(ssh.KeyAlgoED25519)
		case ssh.KeyAlgoECDSA256:
			add(ssh.KeyAlgoECDSA256)
		case ssh.KeyAlgoECDSA384:
			add(ssh.KeyAlgoECDSA384)
		case ssh.KeyAlgoECDSA521:
			add(ssh.KeyAlgoECDSA521)
		case ssh.KeyAlgoRSA:
			add(ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA)
		case ssh.CertAlgoED25519v01:
			add(ssh.CertAlgoED25519v01)
		case ssh.CertAlgoECDSA256v01:
			add(ssh.CertAlgoECDSA256v01)
		case ssh.CertAlgoECDSA384v01:
			add(ssh.CertAlgoECDSA384v01)
		case ssh.CertAlgoECDSA521v01:
			add(ssh.CertAlgoECDSA521v01)
		case ssh.CertAlgoRSASHA256v01:
			add(ssh.CertAlgoRSASHA512v01, ssh.CertAlgoRSASHA256v01)
		}
	}
	return algos
}

func knownHostsPatternMatches(pattern string, candidates []string) bool {
	if strings.HasPrefix(pattern, "|1|") {
		parts := strings.Split(pattern, "|")
		if len(parts) != 4 {
			return false
		}
		salt, err1 := base64.StdEncoding.DecodeString(parts[2])
		hash, err2 := base64.StdEncoding.DecodeString(parts[3])
		if err1 != nil || err2 != nil {
			return false
		}
		for _, c := range candidates {
			mac := hmac.New(sha1.New, salt)
			mac.Write([]byte(c))
			if hmac.Equal(mac.Sum(nil), hash) {
				return true
			}
		}
		return false
	}
	for _, pat := range strings.Split(pattern, ",") {
		for _, c := range candidates {
			if pat == c {
				return true
			}
			if ok, _ := path.Match(pat, c); ok {
				return true
			}
		}
	}
	return false
}
