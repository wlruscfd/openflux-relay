package relay

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestBuildClientLinkSyntheticDionAndroidContract(t *testing.T) {
	p := Profile{Name: "Дом", Transport: "dion", URL: "https://dion.example/event/abc"}
	res := BuildClientLink(p)
	if !res.Available {
		t.Fatalf("expected available DION link, got %+v", res)
	}
	if !strings.HasPrefix(res.Link, androidImportPrefix) {
		t.Fatalf("expected Android ProfileDeepLink prefix, got %q", res.Link)
	}
	if strings.HasPrefix(res.Link, "openflux://v1/") {
		t.Fatalf("must not emit legacy share link: %q", res.Link)
	}
	if strings.Contains(res.Link, "dion.example") {
		t.Fatalf("link must carry encoded payload, not raw URL: %q", res.Link)
	}
	u, err := url.Parse(res.Link)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(u.Scheme, "openflux") || u.Host != "import" {
		t.Fatalf("unexpected URI scheme/host: %q", res.Link)
	}
	if len(u.Query()) != 1 || u.Query().Get("data") == "" {
		t.Fatalf("expected only data query parameter, got %q", u.RawQuery)
	}
	data := u.Query().Get("data")
	if strings.ContainsAny(data, "+/=") {
		t.Fatalf("data must be unpadded base64url, got %q", data)
	}
	raw, err := base64.RawURLEncoding.DecodeString(data)
	if err != nil {
		t.Fatalf("data is not base64url without padding: %v", err)
	}
	var fields map[string]interface{}
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	wantKeys := map[string]bool{
		"name": true, "mode": true, "control_url": true, "key_token": true,
		"transport": true, "doc_url": true, "max_token": true, "max_uid": true,
		"mtu": true, "dns_upstream": true, "force_bootstrap_dns": true, "auto_reconnect": true,
	}
	if len(fields) != len(wantKeys) {
		t.Fatalf("unexpected payload keys: %v", fields)
	}
	for k := range wantKeys {
		if _, ok := fields[k]; !ok {
			t.Fatalf("missing safe payload field %q in %s", k, raw)
		}
	}
	for _, forbidden := range []string{"naive_link", "naive_profile", "ssh", "key_token_secret", "session", "tokens", "client_tokens", "e2e_encryption", "dion_mode", "dion_guests", "dion_turn_source", "doc_urls"} {
		if _, ok := fields[forbidden]; ok {
			t.Fatalf("unexpected field %q in client payload: %s", forbidden, raw)
		}
	}
	if fields["name"] != "Дом" || fields["mode"] != "manual" || fields["transport"] != "dion" ||
		fields["doc_url"] != p.URL || fields["control_url"] != "" || fields["key_token"] != "" ||
		fields["max_token"] != "" || fields["max_uid"].(float64) != 0 || fields["mtu"].(float64) != 1400 ||
		fields["dns_upstream"] != "77.88.8.8" || fields["force_bootstrap_dns"] != "" || fields["auto_reconnect"] != true {
		t.Fatalf("unexpected payload values: %s", raw)
	}
	parsed, ok := androidProfileDeepLinkParse(res.Link)
	if !ok {
		t.Fatalf("Android ProfileDeepLink contract parser rejected link: %s", res.Link)
	}
	if parsed.Name != "Дом" || parsed.Mode != "manual" || parsed.Transport != "dion" ||
		parsed.DocURL != p.URL || parsed.DocURLs != nil || parsed.KeyToken != "" ||
		parsed.ControlURL != "" || parsed.MaxToken != "" || parsed.MaxUID != 0 ||
		parsed.DionMode != "guest" || parsed.DionGuests != 1 || parsed.MTU != 1400 ||
		parsed.DNSUpstream != "77.88.8.8" || parsed.AutoReconnect != true || parsed.E2EEncryption {
		t.Fatalf("unexpected Android parsed profile: %+v", parsed)
	}
}

func TestBuildClientLinkSupportedSimpleTransports(t *testing.T) {
	cases := map[string]string{
		"dion": "dion", "ktalk": "ktalk", "mts": "mts", "telemost": "telemost",
		"yandex": "yandex", "vyandex": "volga", "boards": "boards", "mailru": "mailru",
		"cupsonline": "cupsonline", "avito": "avito", "bitrix": "bitrix", "pruffme": "pruffme",
	}
	for transport, androidName := range cases {
		p := Profile{Name: "Тест " + transport, Transport: transport, URL: "https://example.invalid/resource?id=1"}
		res := BuildClientLink(p)
		if !res.Available || !strings.HasPrefix(res.Link, androidImportPrefix) {
			t.Fatalf("%s: expected Android import link, got %+v", transport, res)
		}
		parsed, ok := androidProfileDeepLinkParse(res.Link)
		if !ok {
			t.Fatalf("%s: contract parser rejected %q", transport, res.Link)
		}
		if parsed.Transport != androidName || parsed.Mode != "manual" || parsed.DocURL != p.URL || parsed.Name != p.Name {
			t.Fatalf("%s: unexpected parsed profile %+v", transport, parsed)
		}
		if transport == "yandex" {
			// Current Android parseTransportName("yandex") falls to DYNAMIC;
			// empty raw value is what decodes to ManualTransport.YANDEX.
			rawLink, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(res.Link, androidImportPrefix))
			var raw map[string]interface{}
			if err := json.Unmarshal(rawLink, &raw); err != nil || raw["transport"] != "" {
				t.Fatalf("yandex raw transport must be empty for Android parser, got %v", raw["transport"])
			}
		}
		if parsed.KeyToken != "" || parsed.ControlURL != "" || parsed.MaxToken != "" || parsed.GuestTokens != "" || parsed.E2EEncryption {
			t.Fatalf("%s: unexpected sensitive field in client payload: %+v", transport, parsed)
		}
	}
}

func TestBuildClientLinkIgnoresServerEgressSecrets(t *testing.T) {
	p := Profile{Name: "Дом", Transport: "dion", URL: "https://example.invalid/room",
		NaiveLink: "quic://user:supersecret@server.invalid:443#label"}
	res := BuildClientLink(p)
	if !res.Available || !strings.HasPrefix(res.Link, androidImportPrefix) {
		t.Fatalf("expected Android client link for transport, got %+v", res)
	}
	rawData := strings.TrimPrefix(res.Link, androidImportPrefix)
	raw, err := base64.RawURLEncoding.DecodeString(rawData)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, forbidden := range []string{"supersecret", "quic://", "server.invalid", "naive", "ssh", "password"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("server/SSH/panel secret leaked into client payload: %s", text)
		}
	}
	parsed, ok := androidProfileDeepLinkParse(res.Link)
	if !ok || parsed.Transport != "dion" || parsed.DocURL != p.URL || parsed.KeyToken != "" || parsed.GuestTokens != "" {
		t.Fatalf("unexpected parsed profile: %+v", parsed)
	}
}

func TestBuildClientLinkRefusesUnconfirmedProfiles(t *testing.T) {
	cases := []Profile{
		{Name: "MAX", Transport: "oneme", URL: "http://#", MaxToken: "secret", MaxUID: 42},
		{Name: "Direct", Transport: "direct", URL: "http://#", Params: map[string]interface{}{"listen": "127.0.0.1:0"}},
		{Name: "Multi", Transport: "yandex_multistream", DocURLs: []string{"https://example.invalid/a", "https://example.invalid/b"}},
		{Name: "Dion session", Transport: "dion", URL: "https://example.invalid/room", Session: "secret-session"},
		{Name: "Dion tokens", Transport: "dion", URL: "https://example.invalid/room", Tokens: "secret-tokens"},
		{Name: "Dion key", Transport: "dion", URL: "https://example.invalid/room", KeyToken: "secret-key"},
		{Name: "Dion e2e", Transport: "dion", URL: "https://example.invalid/room", E2EEncryption: true, KeyToken: "secret-key"},
		{Name: "Dion extra param", Transport: "dion", URL: "https://example.invalid/room", Params: map[string]interface{}{"token": "secret-token"}},
		{Name: "OK", Transport: "ok", URL: "https://example.invalid/x", KeyToken: "secret", Params: map[string]interface{}{"listen": "127.0.0.1:0"}},
		{Name: "Yandex empty", Transport: "yandex", URL: ""},
		{Name: "Bitrix call", Transport: "bitrix-call", URL: "https://example.invalid/call"},
		{Name: "Script", Transport: "script", URL: "https://example.invalid/x", ScriptPath: "C:/secret/flux", ScriptPubkey: "secret"},
		{Name: "Bitrix tokens", Transport: "bitrix", URL: "https://example.invalid/board", Tokens: "secret-tokens"},
		{Name: "Pruffme session", Transport: "pruffme", URL: "https://example.invalid/room", Session: "secret-session"},
		{Name: "Avito cookies", Transport: "avito", URL: "https://example.invalid/item", AvitoCookies: "secret-cookies"},
		{Name: "Legacy codec", Transport: "dion", URL: "https://example.invalid/room", Codec: "legacy"},
	}
	for _, p := range cases {
		res := BuildClientLink(p)
		if res.Available || res.Link != "" {
			t.Fatalf("%+v: must not produce client link: %+v", p, res)
		}
		if res.Reason == "" {
			t.Fatalf("%+v: missing reason", p)
		}
		for _, secret := range []string{"secret", "quic://"} {
			if strings.Contains(res.Reason, secret) {
				t.Fatalf("%+v: reason leaks secret: %q", p, res.Reason)
			}
		}
	}
}

type androidProfileContract struct {
	Name            string
	Mode            string
	ControlURL      string
	KeyToken        string
	Transport       string
	ScriptID        string
	DocURL          string
	DocURLs         []string
	GuestTokens     string
	DionMode        string
	DionGuests      int
	DionTurnSource  string
	MaxToken        string
	MaxUID          int64
	MTU             int
	DNSUpstream     string
	ForceBootstrap  string
	AutoReconnect   bool
	E2EEncryption   bool
	hasDocURLsArray bool
}

// androidProfileDeepLinkParse is an independent, reproducible contract test
// mirroring app/ProfileDeepLink.kt parse/decode for the fields the Relay emits.
func androidProfileDeepLinkParse(link string) (androidProfileContract, bool) {
	var out androidProfileContract
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || !strings.EqualFold(u.Scheme, "openflux") || u.Host != "import" {
		return out, false
	}
	q := u.Query()
	data := q.Get("data")
	if data == "" {
		return out, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(data)
	if err != nil {
		return out, false
	}
	var obj map[string]interface{}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return out, false
	}
	rawTransport, _ := obj["transport"].(string)
	transport, ok := androidParseTransportName(rawTransport)
	if !ok {
		return out, false
	}
	if rawMode, _ := obj["mode"].(string); rawMode != "manual" && rawMode != "key" {
		return out, false
	}
	mode := "key"
	if obj["mode"] == "manual" {
		mode = "manual"
	}
	if transport == "mailru" || transport == "boards" {
		mode = "manual"
	}
	name, _ := obj["name"].(string)
	controlURL, _ := obj["control_url"].(string)
	keyToken, _ := obj["key_token"].(string)
	docURL, _ := obj["doc_url"].(string)
	maxToken, _ := obj["max_token"].(string)
	if _, exists := obj["doc_urls"]; exists {
		arr, ok := obj["doc_urls"].([]interface{})
		if !ok {
			return out, false
		}
		out.hasDocURLsArray = true
		for _, v := range arr {
			s, ok := v.(string)
			if !ok {
				return out, false
			}
			out.DocURLs = append(out.DocURLs, s)
		}
	}
	dionMode := "guest"
	if v, _ := obj["dion_mode"].(string); v == "turn" {
		dionMode = "turn"
	}
	dionGuests := 1
	if v, ok := obj["dion_guests"].(float64); ok && (int(v) == 2 || int(v) == 4) {
		dionGuests = int(v)
	}
	dionTurnSource := "dion"
	if v, _ := obj["dion_turn_source"].(string); v == "control" {
		dionTurnSource = "control"
	}
	maxUID := int64(0)
	if v, ok := obj["max_uid"].(float64); ok {
		maxUID = int64(v)
	}
	mtu := 1400
	if v, ok := obj["mtu"].(float64); ok {
		mtu = int(v)
	}
	dns := "77.88.8.8"
	if v, ok := obj["dns_upstream"].(string); ok {
		dns = v
	}
	forceBootstrap, _ := obj["force_bootstrap_dns"].(string)
	autoReconnect := true
	if v, ok := obj["auto_reconnect"].(bool); ok {
		autoReconnect = v
	}
	e2e := false
	if v, ok := obj["e2e_encryption"].(bool); ok {
		e2e = v
	}
	if transport == "mailru" || transport == "boards" || transport == "telemost" || transport == "dion" ||
		transport == "ktalk" || transport == "cupsonline" || transport == "avito" || transport == "bitrix" ||
		transport == "pruffme" {
		e2e = false
	}
	guestTokens, _ := obj["client_tokens"].(string)
	scriptID := ""
	if transport == "dynamic" {
		scriptID = rawTransport
	}
	out = androidProfileContract{
		Name: name, Mode: mode, ControlURL: controlURL, KeyToken: keyToken,
		Transport: transport, ScriptID: scriptID, DocURL: docURL, DocURLs: out.DocURLs,
		GuestTokens: guestTokens, DionMode: dionMode, DionGuests: dionGuests,
		DionTurnSource: dionTurnSource, MaxToken: maxToken, MaxUID: maxUID,
		MTU: mtu, DNSUpstream: dns, ForceBootstrap: forceBootstrap,
		AutoReconnect: autoReconnect, E2EEncryption: e2e, hasDocURLsArray: out.hasDocURLsArray,
	}
	return out, true
}

func androidParseTransportName(name string) (string, bool) {
	switch name {
	case "volga", "max", "yandex_multistream", "mailru", "boards", "mts", "telemost", "dion", "ktalk", "cupsonline", "avito", "bitrix", "pruffme", "ok", "script":
		return name, true
	}
	if name != "" {
		valid := len(name) <= 64
		for _, r := range name {
			if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
				valid = false
				break
			}
		}
		if valid {
			return "dynamic", true
		}
	}
	return "yandex", true
}
