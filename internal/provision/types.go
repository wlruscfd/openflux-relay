package provision

import (
	"context"
	"encoding/json"
	"time"
)

type Config struct {
	Domain         string `json:"domain"`
	ServerAddr     string `json:"server_addr"`
	SSHUser        string `json:"ssh_user"`
	SSHKeyPath     string `json:"ssh_key_path"`
	SSHPort        int    `json:"ssh_port"`
	KnownHostsPath string `json:"known_hosts_path"`
	SiteRoot       string `json:"site_root"`
	Upstream       string `json:"upstream"`
	StateDir       string `json:"state_dir"`
	SingBoxURL     string `json:"sing_box_url"`
	SingBoxSHA256  string `json:"sing_box_sha256"`
	Listen443      string `json:"listen_443"`
	QUICPort       int    `json:"quic_port"`
	DryRun         bool   `json:"dry_run"`

	TLSCertPath   string `json:"tls_cert_path,omitempty"`
	TLSKeyPath    string `json:"tls_key_path,omitempty"`
	TLSRootCAs    string `json:"tls_root_cas,omitempty"`
	NaiveUsername string `json:"naive_username,omitempty"`
	NaivePassword string `json:"naive_password,omitempty"`

	CaddyMode     string `json:"caddy_mode,omitempty"`
	CaddyfilePath string `json:"caddyfile_path,omitempty"`
	CaddyService  string `json:"caddy_service,omitempty"`
}

type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

type Conflict struct {
	Protocol string `json:"protocol"`
	Address  string `json:"address"`
	Process  string `json:"process,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

type PlanResult struct {
	Ready             bool       `json:"ready"`
	DryRun            bool       `json:"dry_run"`
	Domain            string     `json:"domain"`
	ServerAddr        string     `json:"server_addr"`
	OS                string     `json:"os,omitempty"`
	Arch              string     `json:"arch,omitempty"`
	TemplateID        string     `json:"template_id,omitempty"`
	Existing          bool       `json:"existing"`
	CaddyMode         string     `json:"caddy_mode,omitempty"`
	CaddyVersion      string     `json:"caddy_version,omitempty"`
	CaddyConfigPath   string     `json:"caddy_config_path,omitempty"`
	CaddyService      string     `json:"caddy_service,omitempty"`
	CaddyForwardProxy bool       `json:"caddy_forward_proxy"`
	CaddyHTTP3        bool       `json:"caddy_http3"`
	SSHHostKey        string     `json:"ssh_host_key,omitempty"`
	Checks            []Check    `json:"checks"`
	Conflicts         []Conflict `json:"conflicts,omitempty"`
	Diagnostics       []string   `json:"diagnostics,omitempty"`
	Steps             []string   `json:"steps,omitempty"`
	BackupDir         string     `json:"backup_dir,omitempty"`
	GeneratedAt       string     `json:"generated_at"`
}

type Profile struct {
	URI          string          `json:"uri"`
	Domain       string          `json:"domain"`
	Port         int             `json:"port"`
	Username     string          `json:"username"`
	Password     string          `json:"password"`
	Outbound     json.RawMessage `json:"outbound"`
	LoopbackNote string          `json:"loopback_note,omitempty"`
}

type Result struct {
	OK         bool        `json:"ok"`
	Action     string      `json:"action"`
	DryRun     bool        `json:"dry_run"`
	Message    string      `json:"message,omitempty"`
	Domain     string      `json:"domain,omitempty"`
	TemplateID string      `json:"template_id,omitempty"`
	SiteURL    string      `json:"site_url,omitempty"`
	BackupDir  string      `json:"backup_dir,omitempty"`
	Restored   []string    `json:"restored,omitempty"`
	Removed    []string    `json:"removed,omitempty"`
	Checks     []Check     `json:"checks,omitempty"`
	Profile    *Profile    `json:"profile,omitempty"`
	AccessPath string      `json:"access_path,omitempty"`
	StateDir   string      `json:"state_dir,omitempty"`
	Plan       *PlanResult `json:"plan,omitempty"`
}

type HTTPCheck struct {
	OK          bool   `json:"ok"`
	Status      int    `json:"status,omitempty"`
	Protocol    string `json:"protocol,omitempty"`
	URL         string `json:"url,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	Bytes       int    `json:"bytes,omitempty"`
	Error       string `json:"error,omitempty"`
}

type TLSInfo struct {
	Subject     string   `json:"subject,omitempty"`
	Issuer      string   `json:"issuer,omitempty"`
	DNSNames    []string `json:"dns_names,omitempty"`
	NotBefore   string   `json:"not_before,omitempty"`
	NotAfter    string   `json:"not_after,omitempty"`
	PublicTrust bool     `json:"public_trust"`
	Verified    bool     `json:"verified"`
	Error       string   `json:"error,omitempty"`
}

type AuthCheck struct {
	OK           bool   `json:"ok"`
	Rejected     bool   `json:"rejected"`
	ClientStatus int    `json:"client_status,omitempty"`
	ClientProto  string `json:"client_proto,omitempty"`
	Error        string `json:"error,omitempty"`
}

type VerifyResult struct {
	OK             bool      `json:"ok"`
	Domain         string    `json:"domain"`
	HTTPSPort      int       `json:"https_port"`
	QUICPort       int       `json:"quic_port"`
	PublicTrust    bool      `json:"public_trust"`
	TCP443         Check     `json:"tcp_443"`
	UDP443         Check     `json:"udp_443"`
	NormalHTTPS    HTTPCheck `json:"normal_https"`
	Authorization  AuthCheck `json:"authorization"`
	AuthorizedQUIC HTTPCheck `json:"authorized_quic"`
	RejectedAuth   AuthCheck `json:"rejected_auth"`
	TLS            TLSInfo   `json:"tls"`
	Checks         []Check   `json:"checks"`
	Notes          []string  `json:"notes,omitempty"`
	CheckedAt      string    `json:"checked_at"`
}

type accessFile struct {
	Domain     string `json:"domain"`
	Port       int    `json:"port"`
	QUICPort   int    `json:"quic_port"`
	Username   string `json:"username"`
	Password   string `json:"password"`
	URI        string `json:"uri"`
	TemplateID string `json:"template_id,omitempty"`
}

type manifestEntry struct {
	Path       string `json:"path"`
	Existed    bool   `json:"existed"`
	BackupPath string `json:"backup_path,omitempty"`
	Mode       string `json:"mode,omitempty"`
}

type applyManifest struct {
	AppliedAt        string          `json:"applied_at"`
	Domain           string          `json:"domain"`
	BackupDir        string          `json:"backup_dir"`
	Entries          []manifestEntry `json:"entries"`
	Services         []string        `json:"services"`
	PreviousServices map[string]bool `json:"previous_services,omitempty"`
	CaddyMode        string          `json:"caddy_mode,omitempty"`
	CaddyService     string          `json:"caddy_service,omitempty"`
	CaddyfilePath    string          `json:"caddyfile_path,omitempty"`
}

type runnerFactory func(ctx context.Context, cfg *Config) (remoteRunner, error)

type remoteRunner interface {
	Run(ctx context.Context, script string) (string, string, error)
	RunInput(ctx context.Context, script string, input []byte) ([]byte, string, error)
	WriteFile(ctx context.Context, path string, data []byte, mode uint32) error
	ReadFile(ctx context.Context, path string) ([]byte, error)
	HostKeyFingerprint() string
	Close() error
}

var (
	nowFunc         = time.Now
	openRemoteFunc  runnerFactory
	downloadFunc    = defaultDownload
	lookupIPFunc    = defaultLookupIP
	randomBytesFunc = defaultRandomBytes
	verifyTimeout   = 30 * time.Second
	startupTimeout  = 180 * time.Second
)
