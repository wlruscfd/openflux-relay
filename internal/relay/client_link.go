package relay

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
)

const (
	androidImportPrefix   = "openflux://import?data="
	androidDefaultMTU     = 1400
	androidDefaultDNS     = "77.88.8.8"
	androidImportDataKey  = "data"
	androidImportHostName = "import"
)

// ClientLinkResult describes whether a standalone exit profile has a
// confirmed OpenFlux client link format.
type ClientLinkResult struct {
	Available bool   `json:"available"`
	Link      string `json:"link,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// AndroidProfileLinkPayload is the JSON payload expected by the current
// Android ProfileDeepLink.parse contract (openflux://import?data=<base64url>).
// It intentionally contains only safe manual-profile fields.
type AndroidProfileLinkPayload struct {
	Name              string `json:"name"`
	Mode              string `json:"mode"`
	ControlURL        string `json:"control_url"`
	KeyToken          string `json:"key_token"`
	Transport         string `json:"transport"`
	DocURL            string `json:"doc_url"`
	MTU               int    `json:"mtu"`
	DNSUpstream       string `json:"dns_upstream"`
	ForceBootstrapDNS string `json:"force_bootstrap_dns"`
	AutoReconnect     bool   `json:"auto_reconnect"`
}

// BuildClientLink builds an Android-compatible profile import link
// (openflux://import?data=<base64url-json>) from a simple manual exit profile.
// It deliberately refuses profiles that carry modes, secrets or extra fields
// which the confirmed Android contract does not represent.
func BuildClientLink(p Profile) ClientLinkResult {
	if err := normalizeProfile(&p); err != nil {
		return ClientLinkResult{Reason: "профиль не прошёл проверку"}
	}
	if err := p.Validate(); err != nil {
		return ClientLinkResult{Reason: "профиль не прошёл проверку"}
	}
	if p.Codec != "" && p.Codec != "batched" {
		return ClientLinkResult{Reason: "кодек профиля не подтверждён для клиентской ссылки"}
	}
	clientTransport := ""
	rawTransport := ""
	switch p.Transport {
	case "dion", "ktalk", "mts", "telemost", "mailru", "cupsonline", "avito":
		clientTransport = p.Transport
		rawTransport = p.Transport
	case "script":
		// Only the simple embedded bitrix/pruffme manual profiles have a
		// confirmed Android ManualTransport name. Script params, sessions and
		// tokens are rejected below.
		if p.PackageOnly && (p.ScriptID == "bitrix" || p.ScriptID == "pruffme") &&
			(p.ScriptName == "" || p.ScriptName == p.ScriptID) &&
			p.ScriptPath == "" && p.ScriptPubkey == "" {
			clientTransport = p.ScriptID
			rawTransport = p.ScriptID
		} else {
			return ClientLinkResult{Reason: "для script-профилей формат клиентской ссылки не подтверждён"}
		}
	case "ok":
		return ClientLinkResult{Reason: "OK требует listen/секрет; формат клиентской ссылки не подтверждён"}
	default:
		return ClientLinkResult{Reason: "формат клиентской ссылки для транспорта " + p.Transport + " не подтверждён"}
	}
	if strings.TrimSpace(p.URL) == "" {
		return ClientLinkResult{Reason: "в профиле нет ссылки на комнату или документ"}
	}
	allowNameParam := ""
	if p.Transport == "script" {
		allowNameParam = p.ScriptID
	}
	if !clientParamsAreSafe(p.Params, allowNameParam) {
		return ClientLinkResult{Reason: "профиль содержит параметры или секреты, которых нет в подтверждённом клиентском формате"}
	}
	if p.KeyToken != "" || p.Session != "" || p.Tokens != "" ||
		p.AvitoCookies != "" || p.OKAuthToken != "" || p.OKCookies != "" || p.E2EEncryption ||
		p.ScriptPath != "" || p.ScriptPubkey != "" ||
		(p.ScriptID != "" && p.Transport != "script") ||
		(p.Transport != "script" && p.ScriptName != "") ||
		(p.Transport == "script" && p.ScriptName != "" && p.ScriptName != p.ScriptID) {
		return ClientLinkResult{Reason: "профиль содержит параметры или секреты, которых нет в подтверждённом клиентском формате"}
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = "OpenFlux Relay"
	}
	mtu := p.MTU
	if mtu <= 0 {
		mtu = androidDefaultMTU
	}
	payload := AndroidProfileLinkPayload{
		Name:              name,
		Mode:              "manual",
		ControlURL:        "",
		KeyToken:          "",
		Transport:         rawTransport,
		DocURL:            strings.TrimSpace(p.URL),
		MTU:               mtu,
		DNSUpstream:       androidDefaultDNS,
		ForceBootstrapDNS: "",
		AutoReconnect:     true,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ClientLinkResult{Reason: "не удалось собрать клиентский профиль"}
	}
	link := androidImportPrefix + base64.RawURLEncoding.EncodeToString(raw)
	decoded, ok := parseAndroidClientLink(link)
	if !ok || decoded.Mode != "manual" || decoded.Transport != clientTransport || decoded.DocURL != payload.DocURL || decoded.Name != payload.Name {
		return ClientLinkResult{Reason: "клиентская ссылка не прошла проверку формата Android"}
	}
	return ClientLinkResult{Available: true, Link: link}
}

func clientParamsAreSafe(params map[string]interface{}, allowName string) bool {
	if len(params) == 0 {
		return true
	}
	if allowName == "" {
		return false
	}
	if len(params) != 1 {
		return false
	}
	v, ok := params["name"]
	if !ok {
		return false
	}
	s, ok := v.(string)
	return ok && s == allowName
}

// parseAndroidClientLink mirrors the current Android ProfileDeepLink.parse
// URI/base64url/JSON contract closely enough to validate generated links.
func parseAndroidClientLink(link string) (AndroidProfileLinkPayload, bool) {
	var empty AndroidProfileLinkPayload
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil {
		return empty, false
	}
	if !strings.EqualFold(u.Scheme, "openflux") || u.Host != androidImportHostName {
		return empty, false
	}
	q := u.Query()
	data := q.Get(androidImportDataKey)
	if data == "" {
		return empty, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(data)
	if err != nil {
		return empty, false
	}
	var payload AndroidProfileLinkPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return empty, false
	}
	if payload.Mode != "manual" {
		return empty, false
	}
	// Mirrors current Android parseTransportName(): any valid dynamic id
	// (including removed and script transports) is not a simple manual
	// profile, while empty/unknown names fall back to the DION default.
	canonical := ""
	switch payload.Transport {
	case "mailru", "mts", "telemost", "dion", "ktalk", "cupsonline", "avito", "bitrix", "pruffme", "ok", "script":
		canonical = payload.Transport
	case "":
		canonical = "dion"
	default:
		if androidDynamicTransportID(payload.Transport) {
			return empty, false
		}
		canonical = "dion"
	}
	switch canonical {
	case "mailru", "mts", "telemost", "dion", "ktalk", "cupsonline", "avito", "bitrix", "pruffme":
	default:
		return empty, false
	}
	payload.Transport = canonical
	if payload.ControlURL != "" || payload.KeyToken != "" || payload.ForceBootstrapDNS != "" {
		return empty, false
	}
	if strings.TrimSpace(payload.DocURL) == "" {
		return empty, false
	}
	if payload.Name == "" {
		return empty, false
	}
	if payload.MTU <= 0 || payload.DNSUpstream == "" {
		return empty, false
	}
	return payload, true
}

func androidDynamicTransportID(s string) bool {
	if len(s) < 1 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// AndroidClientTransportName exposes the Android wire name for a Relay profile
// transport when a simple client link is supported.
func AndroidClientTransportName(p Profile) (string, error) {
	res := BuildClientLink(p)
	if !res.Available {
		if res.Reason == "" {
			return "", errors.New("клиентский формат не подтверждён")
		}
		return "", errors.New(res.Reason)
	}
	decoded, ok := parseAndroidClientLink(res.Link)
	if !ok {
		return "", errors.New("клиентская ссылка не прошла проверку формата")
	}
	return decoded.Transport, nil
}
