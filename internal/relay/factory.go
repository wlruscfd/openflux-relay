package relay

import (
	"errors"
	"fmt"
	"strings"

	"github.com/wlruscfd/openflux-relay/internal/openflux/transport"
	"github.com/wlruscfd/openflux-relay/internal/openflux/transport/mts"
	"github.com/wlruscfd/openflux-relay/internal/openflux/transport/registry"
	"github.com/wlruscfd/openflux-relay/internal/openflux/transport/script"
	"github.com/wlruscfd/openflux-relay/internal/openflux/transport/yandex"
)

func BuildExitTransport(p Profile) (transport.Transport, string, error) {
	_ = normalizeProfile(&p)
	if err := p.Validate(); err != nil {
		return nil, "", err
	}
	t := p.Transport
	cfg := transport.DefaultConfig()
	opts := registry.Options{
		Base:              cfg,
		IsExit:            true,
		YandexCookiesFile: p.YandexCookiesFile,
		AvitoCookies:      p.AvitoCookies,
	}
	params := cloneParams(p.Params)
	if t == "script" {
		if p.ScriptID != "" {
			if _, ok := params["name"]; !ok {
				params["name"] = p.ScriptID
			}
		}
	}
	if t == "ok" {
		if p.KeyToken != "" {
			if _, ok := params["secret"]; !ok {
				params["secret"] = p.KeyToken
			}
		}
	}
	if t == "oneme" {
		if _, ok := params["exit"]; !ok {
			params["exit"] = true
		}
	}
	if t == "direct" {
		if _, ok := params["is_exit"]; !ok {
			params["is_exit"] = true
		}
		if p.URL == "" {
			p.URL = "http://#"
		}
	}
	urlValue := strings.TrimSpace(p.URL)
	switch t {
	case "yandex":
		if urlValue == "" {
			return nil, "", errors.New("yandex: url/doc_url is required")
		}
		inner, err := registry.New("yandex", urlValue, params, opts)
		if err != nil {
			return nil, "", err
		}
		yd, ok := inner.(*yandex.YandexDocsTransport)
		if !ok {
			return nil, "", errors.New("yandex: unexpected transport type")
		}
		yd.SetCaptchaSolveMode(yandex.CaptchaSolveModeOff)
		if p.E2EEncryption && p.KeyToken != "" {
			yd.EnableEncryptedSelfCompression(p.KeyToken, true)
		} else {
			yd.EnableSelfCompression()
		}
		return yd, "yandex", nil

	case "yandex_multistream":
		if len(p.DocURLs) < 2 {
			return nil, "", errors.New("yandex_multistream requires at least 2 doc_urls")
		}
		streams := make([]transport.Transport, len(p.DocURLs))
		for i, u := range p.DocURLs {
			u = strings.TrimSpace(u)
			if u == "" {
				return nil, "", errors.New("yandex_multistream has an empty doc_url")
			}
			inner, err := registry.New("yandex", u, params, opts)
			if err != nil {
				return nil, "", err
			}
			yd, ok := inner.(*yandex.YandexDocsTransport)
			if !ok {
				return nil, "", errors.New("yandex_multistream: unexpected transport type")
			}
			yd.SetCaptchaSolveMode(yandex.CaptchaSolveModeOff)
			if p.E2EEncryption && p.KeyToken != "" {
				yd.EnableEncryptedSelfCompressionForStream(p.KeyToken, true, i)
			} else {
				yd.EnableSelfCompression()
			}
			streams[i] = yd
		}
		return transport.NewMultiStreamTransport(streams), "yandex_multistream", nil

	case "dion", "ktalk":
		if p.E2EEncryption {
			return nil, "", fmt.Errorf("%s does not support e2e_encryption", t)
		}
		if urlValue == "" {
			return nil, "", fmt.Errorf("%s: url/doc_url is required", t)
		}
		inner, err := registry.NewBatchedConference(t, urlValue, opts)
		if err != nil {
			return nil, "", err
		}
		return inner, t, nil

	case "telemost":
		if p.E2EEncryption {
			return nil, "", errors.New("telemost does not support e2e_encryption")
		}
		if urlValue == "" {
			return nil, "", errors.New("telemost: url/doc_url is required")
		}
		return yandex.NewTelemostBatched(urlValue, true, cfg), "telemost", nil

	case "mts":
		if urlValue == "" {
			return nil, "", errors.New("mts: url/doc_url is required")
		}
		inner := transport.Transport(mts.NewTransport(urlValue, cfg))
		if p.E2EEncryption && p.KeyToken != "" {
			inner = transport.NewTokenEncryptedTransport(inner, p.KeyToken, true)
		}
		return wrapGenericTransport(inner, p), "mts", nil

	case "boards":
		if urlValue == "" {
			return nil, "", errors.New("boards: url/doc_url is required")
		}
		inner, err := registry.New("boards", urlValue, params, opts)
		if err != nil {
			return nil, "", err
		}
		if p.E2EEncryption && p.KeyToken != "" {
			inner = transport.NewTokenEncryptedTransport(inner, p.KeyToken, true)
		}
		return yandex.NewBoardsBatched(inner), "boards", nil

	case "cupsonline":
		if urlValue == "" {
			return nil, "", errors.New("cupsonline: url/doc_url is required")
		}
		inner, err := registry.New("cupsonline", urlValue, params, opts)
		if err != nil {
			return nil, "", err
		}
		if p.E2EEncryption && p.KeyToken != "" {
			inner = transport.NewTokenEncryptedTransport(inner, p.KeyToken, true)
		}
		if p.Codec == "legacy" {
			return transport.NewCompressedTransport(inner), t, nil
		}
		return transport.NewBatchedTransport(inner), t, nil

	case "vyandex", "mailru", "oneme":
		if urlValue == "" && t != "oneme" {
			return nil, "", fmt.Errorf("%s: url/doc_url is required", t)
		}
		if t == "oneme" {
			if tok, _ := params["token"].(string); strings.TrimSpace(tok) == "" {
				return nil, "", errors.New("oneme/max: token is required")
			}
			if _, ok := params["uid"]; !ok {
				return nil, "", errors.New("oneme/max: uid is required")
			}
		}
		inner, err := registry.New(t, urlValue, params, opts)
		if err != nil {
			return nil, "", err
		}
		if p.E2EEncryption && p.KeyToken != "" {
			inner = transport.NewTokenEncryptedTransport(inner, p.KeyToken, true)
		}
		return wrapGenericTransport(inner, p), t, nil

	case "avito", "ok", "direct":
		if p.E2EEncryption {
			return nil, "", fmt.Errorf("%s does not support e2e_encryption", t)
		}
		if t == "avito" && urlValue == "" {
			return nil, "", errors.New("avito: url/doc_url is required")
		}
		if t == "ok" {
			if _, ok := params["listen"]; !ok {
				return nil, "", errors.New("ok: exit profile needs params.listen")
			}
		}
		inner, err := registry.New(t, urlValue, params, opts)
		if err != nil {
			return nil, "", err
		}
		return inner, t, nil

	case "script":
		if err := prepareScriptParams(&p, params); err != nil {
			return nil, "", err
		}
		if p.E2EEncryption && p.KeyToken != "" {
			inner, err := registry.New("script", urlValue, params, opts)
			if err != nil {
				return nil, "", err
			}
			enc := transport.NewTokenEncryptedTransport(inner, p.KeyToken, true)
			if p.PackageOnly {
				return enc, "script", nil
			}
			if scriptIsBatched(p, params) {
				return transport.NewBatchedTransport(enc), "script", nil
			}
			return wrapGenericTransport(enc, p), "script", nil
		}
		inner, err := registry.New("script", urlValue, params, opts)
		if err != nil {
			return nil, "", err
		}
		if p.PackageOnly {
			return inner, "script", nil
		}
		if scriptIsBatched(p, params) {
			return transport.NewBatchedTransport(inner), "script", nil
		}
		return wrapGenericTransport(inner, p), "script", nil
	}
	return nil, "", fmt.Errorf("unsupported transport %q", t)
}

func prepareScriptParams(p *Profile, params map[string]interface{}) error {
	name, _ := params["name"].(string)
	if name == "" {
		name = p.ScriptID
	}
	if name == "" {
		name = p.ScriptName
	}
	path, _ := params["path"].(string)
	urlValue := strings.TrimSpace(p.URL)
	if path == "" && embeddedScriptAvailable(name) {
		if urlValue == "" {
			return fmt.Errorf("%s: url/doc_url is required", name)
		}
		materialized, key, err := materializeEmbeddedScript(name)
		if err != nil {
			return err
		}
		params["path"] = materialized
		params["pubkey"] = key
		params["name"] = name
		p.PackageOnly = true
		p.ScriptID = name
		if _, ok := params["exit"]; !ok {
			params["exit"] = true
		}
		return nil
	}
	if path == "" {
		return errors.New("script: params.path or an embedded script name (bitrix, pruffme, bitrix-call) is required")
	}
	if _, ok := params["pubkey"]; !ok || params["pubkey"] == "" {
		if name != "" {
			if key, err := script.ProjectPackageKey(path, name); err == nil {
				params["pubkey"] = key
			}
		}
	}
	if _, ok := params["pubkey"]; !ok || params["pubkey"] == "" {
		return errors.New("script: params.pubkey is required (or provide an officially signed package with script_id)")
	}
	if _, ok := params["name"]; !ok || params["name"] == "" {
		if name != "" {
			params["name"] = name
		}
	}
	return nil
}

func scriptIsBatched(p Profile, params map[string]interface{}) bool {
	if p.Codec == "batched" {
		return true
	}
	if p.Codec == "legacy" {
		return false
	}
	if p.ScriptID == "dion" {
		return true
	}
	name, _ := params["name"].(string)
	return strings.EqualFold(name, "dion")
}

func wrapGenericTransport(inner transport.Transport, p Profile) transport.Transport {
	if p.Codec == "batched" {
		return transport.NewBatchedTransport(inner)
	}
	return transport.NewCompressedTransport(inner)
}

func cloneParams(in map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
