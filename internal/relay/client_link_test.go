package relay

import (
	"strings"
	"testing"
)

func TestBuildClientLinkConfirmedFormats(t *testing.T) {
	for _, transport := range []string{"dion", "ktalk", "telemost", "yandex", "vyandex", "boards", "mailru", "cupsonline"} {
		p := Profile{Transport: transport, URL: "https://example.invalid/room"}
		res := BuildClientLink(p)
		if !res.Available || !strings.HasPrefix(res.Link, "openflux://v1/") {
			t.Fatalf("%s: expected client link, got %+v", transport, res)
		}
		if strings.Contains(res.Link, "example.invalid") {
			t.Fatalf("%s: link must be packed, not raw URL", transport)
		}
		roundTrip, err := ParseProfile([]byte(res.Link))
		if err != nil || roundTrip.Transport != transport || roundTrip.URL != p.URL {
			t.Fatalf("%s: roundtrip failed: %+v %v", transport, roundTrip, err)
		}
	}
}

func TestBuildClientLinkIgnoresServerEgressSecrets(t *testing.T) {
	p := Profile{Transport: "dion", URL: "https://example.invalid/room", NaiveLink: "quic://user:pass@server.invalid:443#label"}
	res := BuildClientLink(p)
	if !res.Available || !strings.HasPrefix(res.Link, "openflux://v1/") {
		t.Fatalf("expected client link for transport, got %+v", res)
	}
	roundTrip, err := ParseProfile([]byte(res.Link))
	if err != nil {
		t.Fatal(err)
	}
	if roundTrip.Transport != "dion" || roundTrip.NaiveProfileInline != "" || roundTrip.NaiveLink != "" {
		t.Fatalf("server egress secret must not leak into client link: %+v", roundTrip)
	}
}

func TestBuildClientLinkRefusesUnconfirmedProfiles(t *testing.T) {
	cases := []Profile{
		{Transport: "oneme", URL: "http://#", MaxToken: "secret", MaxUID: 42},
		{Transport: "bitrix", URL: "https://example.invalid/board"},
		{Transport: "direct", URL: "http://#", Params: map[string]interface{}{"listen": "127.0.0.1:0"}},
		{Transport: "yandex_multistream", DocURLs: []string{"https://example.invalid/a", "https://example.invalid/b"}},
		{Transport: "dion", URL: "https://example.invalid/room", Session: "secret-session"},
		{Transport: "dion", URL: "https://example.invalid/room", KeyToken: "secret-key"},
		{Transport: "mts", URL: "https://example.invalid/room"},
		{Transport: "ok", URL: "https://example.invalid/x", KeyToken: "secret"},
		{Transport: "yandex", URL: ""},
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
