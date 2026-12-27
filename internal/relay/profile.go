package relay

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/wlruscfd/openflux-relay/internal/openflux/share"
)

const maxProfileBytes = 256 << 10

type Profile struct {
	Name               string                 `json:"name,omitempty"`
	Transport          string                 `json:"transport"`
	URL                string                 `json:"url,omitempty"`
	DocURL             string                 `json:"doc_url,omitempty"`
	DocURLs            []string               `json:"doc_urls,omitempty"`
	Params             map[string]interface{} `json:"params,omitempty"`
	Codec              string                 `json:"codec,omitempty"`
	MTU                int                    `json:"mtu,omitempty"`
	Mode               string                 `json:"mode,omitempty"`
	ExitMode           string                 `json:"exit_mode,omitempty"`
	MaxToken           string                 `json:"max_token,omitempty"`
	MaxUID             int64                  `json:"max_uid,omitempty"`
	KeyToken           string                 `json:"key_token,omitempty"`
	OKAuthToken        string                 `json:"ok_auth_token,omitempty"`
	OKCookies          string                 `json:"ok_cookies,omitempty"`
	ScriptsDir         string                 `json:"scripts_dir,omitempty"`
	AvitoCookies       string                 `json:"avito_cookies,omitempty"`
	ScriptID           string                 `json:"script_id,omitempty"`
	ScriptPath         string                 `json:"script_path,omitempty"`
	ScriptPubkey       string                 `json:"script_pubkey,omitempty"`
	ScriptName         string                 `json:"script_name,omitempty"`
	Tokens             string                 `json:"tokens,omitempty"`
	Session            string                 `json:"session,omitempty"`
	E2EEncryption      bool                   `json:"e2e_encryption,omitempty"`
	NaiveLink          string                 `json:"naive_link,omitempty"`
	YandexCookiesFile  string                 `json:"yandex_cookies_file,omitempty"`
	NaiveProfileInline string                 `json:"naive_profile,omitempty"`
	PackageOnly        bool                   `json:"-"`
}

func ValidateSecretSource(spec string) error {
	if spec == "" {
		return errors.New("profile path or '-' (stdin) is required")
	}
	if spec == "-" {
		return nil
	}
	if strings.ContainsAny(spec, "\r\n") || strings.Contains(spec, "://") || strings.HasPrefix(strings.TrimSpace(spec), "{") || strings.HasPrefix(strings.TrimSpace(spec), "[") {
		return errors.New("secrets must be read from a protected file or stdin; inline links/JSON are not accepted in arguments")
	}
	return nil
}

func ReadSecretSource(spec string, stdin io.Reader) ([]byte, error) {
	if err := ValidateSecretSource(spec); err != nil {
		return nil, err
	}
	if spec == "-" {
		if stdin == nil {
			return nil, errors.New("stdin is not available")
		}
		data, err := io.ReadAll(io.LimitReader(stdin, maxProfileBytes+1))
		if err != nil {
			return nil, fmt.Errorf("read stdin: %w", err)
		}
		if len(data) > maxProfileBytes {
			return nil, errors.New("profile from stdin is too large")
		}
		if len(bytes.TrimSpace(data)) == 0 {
			return nil, errors.New("profile from stdin is empty")
		}
		return data, nil
	}
	info, err := os.Lstat(spec)
	if err != nil {
		return nil, fmt.Errorf("open profile: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("profile must not be a symbolic link")
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("profile must be a regular file")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("profile file is accessible to group or others; chmod 600 it first")
	}
	f, err := os.Open(spec)
	if err != nil {
		return nil, fmt.Errorf("open profile: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxProfileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read profile: %w", err)
	}
	if len(data) > maxProfileBytes {
		return nil, errors.New("profile is too large")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("profile is empty")
	}
	return data, nil
}

func LoadProfile(spec string, stdin io.Reader) (Profile, error) {
	data, err := ReadSecretSource(spec, stdin)
	if err != nil {
		return Profile{}, err
	}
	return ParseProfile(data)
}

func ParseProfile(data []byte) (Profile, error) {
	text := strings.TrimSpace(string(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})))
	if text == "" {
		return Profile{}, errors.New("profile is empty")
	}
	var p Profile
	var err error
	switch {
	case strings.HasPrefix(text, "openflux://"):
		p, err = profileFromShareLink(text)
	case strings.HasPrefix(text, "{"):
		if err = json.Unmarshal([]byte(text), &p); err != nil {
			return Profile{}, errors.New("profile JSON is invalid")
		}
		err = normalizeProfile(&p)
	case strings.HasPrefix(text, "["):
		p, err = profileFromConf(text)
	default:
		p, err = profileFromConf(text)
	}
	if err != nil {
		return Profile{}, err
	}
	if err := p.Validate(); err != nil {
		return Profile{}, err
	}
	return p, nil
}

func profileFromShareLink(link string) (Profile, error) {
	cfg, err := share.Decode(link)
	if err != nil {
		return Profile{}, errors.New("openflux:// link is invalid or unsupported")
	}
	if cfg.Mode == share.ModeStream {
		return Profile{}, errors.New("stream-mode openflux:// links are not supported by standalone exit")
	}
	if cfg.Negotiate || cfg.Secret != "" {
		return Profile{}, errors.New("negotiated/encrypted openflux:// links are not supported; use a classic transport profile")
	}
	if len(cfg.Transports) != 1 {
		return Profile{}, errors.New("standalone exit needs a profile with exactly one classic transport")
	}
	t := cfg.Transports[0]
	p := Profile{Transport: t.Type}
	if t.Type == "direct" {
		p.URL = "http://#"
		p.Params = map[string]interface{}{"listen": t.Dial, "is_exit": true}
	} else {
		p.URL = t.URL
	}
	if cfg.Codec != "" {
		p.Codec = cfg.Codec
	}
	return p, nil
}

func profileFromConf(text string) (Profile, error) {
	var current string
	values := map[string]map[string]string{}
	var order []string
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			body := strings.TrimSpace(line[1 : len(line)-1])
			if strings.EqualFold(body, "Interface") {
				current = "Interface"
			} else if strings.HasPrefix(strings.ToLower(body), "transport") {
				name := strings.TrimSpace(body[len("Transport"):])
				name = strings.Trim(name, `"`)
				if name == "" {
					name = "default"
				}
				current = "Transport:" + name
				order = append(order, name)
			} else {
				return Profile{}, fmt.Errorf("unknown profile section [%s]", body)
			}
			if _, ok := values[current]; !ok {
				values[current] = map[string]string{}
			}
			continue
		}
		if current == "" {
			return Profile{}, errors.New("profile line outside a section")
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return Profile{}, errors.New("profile line must be key = value")
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if i := strings.IndexAny(v, "#;"); i >= 0 {
			v = strings.TrimSpace(v[:i])
		}
		values[current][strings.ToLower(k)] = v
	}
	if err := sc.Err(); err != nil {
		return Profile{}, fmt.Errorf("read profile: %w", err)
	}
	if len(order) == 0 {
		return Profile{}, errors.New("profile is not recognized as JSON, .conf or openflux://")
	}
	vals := values["Transport:"+order[0]]
	p := Profile{Transport: vals["type"]}
	p.URL = vals["url"]
	p.Codec = vals["codec"]
	if v := vals["params"]; v != "" {
		raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(v, "="))
		if err != nil {
			return Profile{}, errors.New("profile Params is not valid base64url")
		}
		var params map[string]interface{}
		if err := json.Unmarshal(raw, &params); err != nil {
			return Profile{}, errors.New("profile Params is not valid JSON")
		}
		p.Params = params
	}
	if v := vals["max_token"]; v != "" {
		p.MaxToken = v
	}
	if v := vals["max_uid"]; v != "" {
		p.MaxUID, _ = strconv.ParseInt(v, 10, 64)
	}
	if v := vals["key_token"]; v != "" {
		p.KeyToken = v
	}
	if v := vals["e2e_encryption"]; v != "" {
		p.E2EEncryption, _ = strconv.ParseBool(v)
	}
	if v := vals["mtu"]; v != "" {
		p.MTU, _ = strconv.Atoi(v)
	}
	if v := vals["mode"]; v != "" {
		p.Mode = v
	}
	if v := vals["script_path"]; v != "" {
		p.ScriptPath = v
	}
	if v := vals["script_pubkey"]; v != "" {
		p.ScriptPubkey = v
	}
	if v := vals["script_name"]; v != "" {
		p.ScriptName = v
	}
	return p, normalizeProfile(&p)
}

func normalizeProfile(p *Profile) error {
	p.Transport = strings.ToLower(strings.TrimSpace(p.Transport))
	if p.Transport == "" {
		p.Transport = "yandex"
	}
	switch p.Transport {
	case "volga", "yandex_volga":
		p.Transport = "vyandex"
	case "max":
		p.Transport = "oneme"
	case "bitrix", "pruffme", "bitrix-call":
		p.PackageOnly = true
		p.ScriptID = p.Transport
		if p.ScriptName == "" {
			p.ScriptName = p.Transport
		}
		p.Transport = "script"
	}
	if p.Params == nil {
		p.Params = map[string]interface{}{}
	}
	if p.URL == "" {
		p.URL = p.DocURL
	}
	if p.Mode == "manual" {
		p.Mode = ""
	}
	if p.ExitMode != "" && p.Mode == "" {
		p.Mode = p.ExitMode
	}
	if p.MaxToken != "" {
		if _, ok := p.Params["token"]; !ok {
			p.Params["token"] = p.MaxToken
		}
	}
	if p.MaxUID != 0 {
		if _, ok := p.Params["uid"]; !ok {
			p.Params["uid"] = strconv.FormatInt(p.MaxUID, 10)
		}
	}
	if p.AvitoCookies != "" {
		if _, ok := p.Params["cookies"]; !ok {
			p.Params["cookies"] = p.AvitoCookies
		}
	}
	if p.ScriptPath != "" {
		p.Params["path"] = p.ScriptPath
	}
	if p.ScriptPubkey != "" {
		p.Params["pubkey"] = p.ScriptPubkey
	}
	if p.ScriptName != "" {
		p.Params["name"] = p.ScriptName
	}
	if p.Transport == "script" {
		if p.ScriptID != "" {
			if _, ok := p.Params["name"]; !ok {
				p.Params["name"] = p.ScriptID
			}
		}
		if p.Session != "" {
			if _, ok := p.Params["session"]; !ok {
				p.Params["session"] = p.Session
			}
		}
		if p.Tokens != "" {
			if _, ok := p.Params["tokens"]; !ok {
				p.Params["tokens"] = p.Tokens
			}
		}
		if _, ok := p.Params["path"]; !ok {
			if p.ScriptsDir != "" && p.ScriptID != "" {
				for _, ext := range []string{".flux", ".js"} {
					candidate := filepath.Join(p.ScriptsDir, p.ScriptID+ext)
					if st, err := os.Stat(candidate); err == nil && st.Mode().IsRegular() {
						p.Params["path"] = candidate
						break
					}
				}
			}
		}
	}
	if p.NaiveProfileInline == "" {
		p.NaiveProfileInline = p.NaiveLink
	}
	return nil
}

func (p Profile) Validate() error {
	switch p.Transport {
	case "yandex", "vyandex", "boards", "mailru", "cupsonline", "avito", "telemost", "ktalk", "dion", "oneme", "ok", "direct", "script", "mts", "yandex_multistream":
	default:
		return fmt.Errorf("unsupported transport %q", p.Transport)
	}
	if p.Mode != "" && p.Mode != "proxy" && p.Mode != "raw" {
		return fmt.Errorf("unsupported mode %q", p.Mode)
	}
	if p.Codec != "" && p.Codec != "legacy" && p.Codec != "batched" {
		return fmt.Errorf("unsupported codec %q", p.Codec)
	}
	if p.E2EEncryption && p.KeyToken == "" {
		return errors.New("e2e_encryption needs key_token")
	}
	return nil
}

type NaiveLink struct {
	Server     string
	Port       int
	Username   string
	Password   string
	ServerName string
	QUIC       bool
	Label      string
}

func ParseNaiveLink(data []byte) (NaiveLink, error) {
	text := strings.TrimSpace(string(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})))
	if text == "" {
		return NaiveLink{}, errors.New("naive profile is empty")
	}
	if strings.HasPrefix(text, "{") {
		var wrapper struct {
			Link string `json:"link"`
		}
		if err := json.Unmarshal([]byte(text), &wrapper); err != nil || strings.TrimSpace(wrapper.Link) == "" {
			return NaiveLink{}, errors.New("naive profile JSON must contain a link field")
		}
		text = strings.TrimSpace(wrapper.Link)
	}
	u, err := url.Parse(text)
	if err != nil {
		return NaiveLink{}, errors.New("naive link is invalid")
	}
	scheme := strings.ToLower(u.Scheme)
	var quic bool
	switch scheme {
	case "quic", "naive+quic":
		quic = true
	case "https", "naive+https", "naive":
		quic = false
	default:
		return NaiveLink{}, fmt.Errorf("unsupported naive link scheme %q (want quic://)", u.Scheme)
	}
	if u.User == nil {
		return NaiveLink{}, errors.New("naive link must contain username and password")
	}
	user := u.User.Username()
	pass, ok := u.User.Password()
	if !ok || user == "" || pass == "" {
		return NaiveLink{}, errors.New("naive link must contain non-empty username and password")
	}
	host := u.Hostname()
	if host == "" {
		return NaiveLink{}, errors.New("naive link must contain a server host")
	}
	port := 443
	if p := u.Port(); p != "" {
		parsed, err := strconv.Atoi(p)
		if err != nil || parsed < 1 || parsed > 65535 {
			return NaiveLink{}, errors.New("naive link port is invalid")
		}
		port = parsed
	}
	return NaiveLink{
		Server:     host,
		Port:       port,
		Username:   user,
		Password:   pass,
		ServerName: host,
		QUIC:       quic,
		Label:      u.Fragment,
	}, nil
}

func LoadNaiveLink(spec string, stdin io.Reader) (NaiveLink, error) {
	data, err := ReadSecretSource(spec, stdin)
	if err != nil {
		return NaiveLink{}, err
	}
	return ParseNaiveLink(data)
}
