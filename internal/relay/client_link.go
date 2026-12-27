package relay

import (
	"strings"

	"github.com/wlruscfd/openflux-relay/internal/openflux/share"
)

// ClientLinkResult describes whether a standalone exit profile has a
// confirmed OpenFlux client link format.
type ClientLinkResult struct {
	Available bool   `json:"available"`
	Link      string `json:"link,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// BuildClientLink builds an openflux:// client link from a simple classic
// exit profile. It deliberately refuses profiles that carry fields the client
// share format cannot represent, so the GUI never presents an incomplete link.
func BuildClientLink(p Profile) ClientLinkResult {
	if err := normalizeProfile(&p); err != nil {
		return ClientLinkResult{Reason: "profile is invalid"}
	}
	if err := p.Validate(); err != nil {
		return ClientLinkResult{Reason: "profile is invalid"}
	}
	if p.PackageOnly || p.Transport == "script" || p.ScriptID != "" {
		return ClientLinkResult{Reason: "для script-профилей формат клиентской ссылки не подтверждён"}
	}
	if p.Transport == "direct" {
		return ClientLinkResult{Reason: "direct — локальный тестовый транспорт без клиентской ссылки"}
	}
	if p.Transport == "yandex_multistream" {
		return ClientLinkResult{Reason: "yandex_multistream требует negotiated-сессии, формат ссылки не подтверждён"}
	}
	if strings.TrimSpace(p.URL) == "" {
		return ClientLinkResult{Reason: "в профиле нет ссылки на комнату или документ"}
	}
	if len(p.Params) > 0 || p.MaxToken != "" || p.KeyToken != "" || p.Session != "" || p.Tokens != "" ||
		p.AvitoCookies != "" || p.OKAuthToken != "" || p.OKCookies != "" || p.E2EEncryption ||
		p.ScriptPath != "" || p.ScriptPubkey != "" || p.ScriptName != "" || p.ScriptID != "" ||
		p.MaxUID != 0 || len(p.DocURLs) > 0 {
		return ClientLinkResult{Reason: "профиль содержит параметры или секреты, которых нет в подтверждённом клиентском формате"}
	}
	link, err := share.MakeLink(share.Config{
		Codec:      p.Codec,
		Transports: []share.Transport{{Type: p.Transport, URL: strings.TrimSpace(p.URL)}},
	})
	if err != nil {
		return ClientLinkResult{Reason: "клиентский формат не поддерживает транспорт " + p.Transport}
	}
	if _, err := share.Decode(link); err != nil {
		return ClientLinkResult{Reason: "клиентская ссылка не прошла проверку формата"}
	}
	roundTrip, err := ParseProfile([]byte(link))
	if err != nil {
		return ClientLinkResult{Reason: "клиентская ссылка не читается как профиль OpenFlux"}
	}
	if roundTrip.Transport != p.Transport || strings.TrimSpace(roundTrip.URL) != strings.TrimSpace(p.URL) {
		return ClientLinkResult{Reason: "клиентская ссылка не совпала с профилем"}
	}
	if link == "" {
		return ClientLinkResult{Reason: "клиентская ссылка пустая"}
	}
	return ClientLinkResult{Available: true, Link: link}
}
