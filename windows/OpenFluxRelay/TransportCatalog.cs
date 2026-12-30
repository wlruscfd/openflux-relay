using System;
using System.Collections.Generic;
using System.Globalization;
using System.Linq;

namespace OpenFluxRelay
{
    public class TransportInfo
    {
        public string Key { get; set; }
        public string Label { get; set; }
        public string UrlLabel { get; set; }
        public bool UrlRequired { get; set; }
        public bool NeedsListen { get; set; }
        public bool NeedsKey { get; set; }
        public string UrlPlaceholder { get; set; }
    }

    public static class TransportCatalog
    {
        public static readonly List<TransportInfo> All = new List<TransportInfo>
        {
            new TransportInfo { Key = "dion", Label = "DION", UrlLabel = "Ссылка на событие", UrlRequired = true, UrlPlaceholder = "https://dion.vc/event/..." },
            new TransportInfo { Key = "ktalk", Label = "Контур.Толк", UrlLabel = "Ссылка на комнату", UrlRequired = true, UrlPlaceholder = "https://ktalk.ru/..." },
            new TransportInfo { Key = "mts", Label = "МТС Линк", UrlLabel = "Ссылка на комнату", UrlRequired = true, UrlPlaceholder = "https://mts-link.ru/..." },
            new TransportInfo { Key = "telemost", Label = "Телемост", UrlLabel = "Ссылка на конференцию", UrlRequired = true, UrlPlaceholder = "https://telemost.yandex.ru/j/..." },
            new TransportInfo { Key = "mailru", Label = "Mail.ru", UrlLabel = "Ссылка на документ", UrlRequired = true, UrlPlaceholder = "https://..." },
            new TransportInfo { Key = "cupsonline", Label = "Cups.online", UrlLabel = "Ссылка на комнату", UrlRequired = true, UrlPlaceholder = "https://..." },
            new TransportInfo { Key = "avito", Label = "Avito", UrlLabel = "Ссылка на объявление", UrlRequired = true, UrlPlaceholder = "https://..." },
            new TransportInfo { Key = "ok", Label = "OK", UrlLabel = "Ссылка (необязательно)", UrlRequired = false, NeedsListen = true, NeedsKey = true, UrlPlaceholder = "" },
            new TransportInfo { Key = "bitrix", Label = "Bitrix24", UrlLabel = "Ссылка на доску", UrlRequired = true, UrlPlaceholder = "https://..." },
            new TransportInfo { Key = "pruffme", Label = "Pruffme", UrlLabel = "Ссылка на комнату", UrlRequired = true, UrlPlaceholder = "https://..." },
            new TransportInfo { Key = "bitrix-call", Label = "Bitrix24 Звонок", UrlLabel = "Ссылка на звонок", UrlRequired = true, UrlPlaceholder = "https://..." }
        };

        public static TransportInfo Find(string key)
        {
            foreach (var t in All)
            {
                if (string.Equals(t.Key, key, StringComparison.OrdinalIgnoreCase)) return t;
            }
            return All[0];
        }

        public static string LabelFor(string key)
        {
            if (string.IsNullOrEmpty(key)) return "";
            return Find(key).Label;
        }

        public static string ValidateDraft(ProfileRecord p, IEnumerable<ProfileRecord> existing)
        {
            if (p == null) return "Профиль не задан";
            if (string.IsNullOrWhiteSpace(p.Name)) return "Укажите имя профиля";
            if (existing != null && existing.Any(x => x != null && !ReferenceEquals(x, p) && x.Id != p.Id &&
                string.Equals((x.Name ?? "").Trim(), p.Name.Trim(), StringComparison.OrdinalIgnoreCase)))
                return "Профиль с таким именем уже есть";
            var info = Find(p.Transport);
            if (info.UrlRequired && string.IsNullOrWhiteSpace(p.Url)) return "Поле <" + info.UrlLabel + "> обязательно";
            if (info.NeedsListen && string.IsNullOrWhiteSpace(p.Listen)) return "Укажите адрес прослушивания";
            if (info.NeedsKey && string.IsNullOrWhiteSpace(p.KeyToken)) return "Укажите ключ";
            return null;
        }

        public static string BuildGoProfileJson(ProfileRecord p, ServerRecord server, bool includeEgress)
        {
            var dict = new Dictionary<string, object>();
            var t = p.Transport ?? "";
            if (!string.IsNullOrWhiteSpace(p.Name)) dict["name"] = p.Name.Trim();
            dict["transport"] = t;
            if (!string.IsNullOrWhiteSpace(p.Url)) dict["url"] = p.Url.Trim();
            if (t == "ok")
            {
                var prm = new Dictionary<string, object> { { "listen", (p.Listen ?? "").Trim() } };
                if (!string.IsNullOrWhiteSpace(p.KeyToken)) prm["secret"] = p.KeyToken.Trim();
                dict["params"] = prm;
            }
            if (t == "bitrix" || t == "pruffme" || t == "bitrix-call")
            {
                if (!string.IsNullOrWhiteSpace(p.Session)) dict["session"] = p.Session;
                if (!string.IsNullOrWhiteSpace(p.Tokens)) dict["tokens"] = p.Tokens;
                if (!string.IsNullOrWhiteSpace(p.KeyToken)) dict["key_token"] = p.KeyToken;
            }
            if (includeEgress && p.Egress == "naive" && server != null && !string.IsNullOrWhiteSpace(server.NaiveUri))
            {
                dict["naive_link"] = server.NaiveUri;
            }
            return JsonUtil.Serialize(dict);
        }

        public static string BuildControlRequest(ProfileRecord p, ServerRecord server, string name)
        {
            var profile = BuildGoProfileJson(p, server, true);
            var dict = new Dictionary<string, object>
            {
                { "command", "start" },
                { "mode", p.Egress == "naive" ? "naive" : "direct" },
                { "allow_direct_fallback", false },
                { "profile", JsonUtil.ParseObject(profile) }
            };
            if (JsonUtil.ParseObject(profile) == null) dict["profile"] = new Dictionary<string, object>();
            return JsonUtil.Serialize(dict);
        }

        public static string NaiveEndpointSummary(ServerRecord server)
        {
            if (server == null) return "Сервер не настроен";
            var host = (server.Domain ?? "").Trim();
            int port = 443;
            Uri uri;
            if (!string.IsNullOrWhiteSpace(server.NaiveUri) && Uri.TryCreate(server.NaiveUri.Trim(), UriKind.Absolute, out uri))
            {
                if (uri.Port > 0) port = uri.Port;
                if (host.Length == 0 && !string.IsNullOrWhiteSpace(uri.Host)) host = uri.Host;
            }
            if (host.Length == 0) host = "сервер";
            return host + " · UDP " + port.ToString(CultureInfo.InvariantCulture);
        }

        public static string DisplayUrl(string url)
        {
            url = (url ?? "").Trim();
            if (url.Length == 0) return "";
            if (url.StartsWith("http://#", StringComparison.OrdinalIgnoreCase)) return "Локальный тестовый";
            Uri uri;
            if (Uri.TryCreate(url, UriKind.Absolute, out uri))
            {
                if (uri.Scheme == "http" || uri.Scheme == "https" || uri.Scheme == "ftp")
                {
                    var path = uri.AbsolutePath;
                    if (path == "/") path = "";
                    var shown = uri.Host + path;
                    if (shown.Length > 70) shown = shown.Substring(0, 67) + "...";
                    return shown;
                }
                return uri.Scheme + "://...";
            }
            return "Ссылка задана";
        }

        public static string RoomTitle(ProfileRecord p)
        {
            if (p == null) return "";
            switch (p.Transport)
            {
                case "dion": return "Комната DION";
                case "ktalk": return "Комната Контур.Толк";
                case "mts": return "Комната МТС Линк";
                case "telemost": return "Комната Телемост";
                case "mailru": return "Документ Mail.ru";
                case "cupsonline": return "Комната Cups.online";
                case "avito": return "Объявление Avito";
                case "ok": return "OK";
                case "bitrix": return "Доска Bitrix24";
                case "pruffme": return "Комната Pruffme";
                case "bitrix-call": return "Звонок Bitrix24";
                default: return Find(p.Transport).UrlLabel;
            }
        }

        public static string RoomSummary(ProfileRecord p)
        {
            if (p == null) return "";
            if (p.Transport == "ok") return (p.Listen ?? "listen не задан");
            return DisplayUrl(p.Url);
        }
    }
}
