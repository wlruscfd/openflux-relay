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
        public bool IsList { get; set; }
        public bool NeedsToken { get; set; }
        public bool NeedsUid { get; set; }
        public bool NeedsListen { get; set; }
        public bool NeedsKey { get; set; }
        public string UrlPlaceholder { get; set; }
    }

    public static class TransportCatalog
    {
        public static readonly List<TransportInfo> All = new List<TransportInfo>
        {
            new TransportInfo { Key = "dion", Label = "DION", UrlLabel = "Ссылка на комнату", UrlRequired = true, UrlPlaceholder = "https://dion.vc/event/..." },
            new TransportInfo { Key = "ktalk", Label = "Контур.Толк", UrlLabel = "Ссылка на комнату", UrlRequired = true, UrlPlaceholder = "https://ktalk.ru/..." },
            new TransportInfo { Key = "mts", Label = "МТС Линк", UrlLabel = "Ссылка на комнату", UrlRequired = true, UrlPlaceholder = "https://mts-link.ru/..." },
            new TransportInfo { Key = "telemost", Label = "Телемост", UrlLabel = "Ссылка на комнату", UrlRequired = true, UrlPlaceholder = "https://telemost.yandex.ru/j/..." },
            new TransportInfo { Key = "yandex", Label = "Яндекс Документы", UrlLabel = "Ссылка на документ", UrlRequired = true, UrlPlaceholder = "https://docs.yandex.ru/..." },
            new TransportInfo { Key = "vyandex", Label = "Яндекс Волга", UrlLabel = "Ссылка на документ", UrlRequired = true, UrlPlaceholder = "https://docs.yandex.ru/..." },
            new TransportInfo { Key = "yandex_multistream", Label = "Яндекс Мультипоток", UrlLabel = "Ссылки на документы (по одной в строке)", UrlRequired = true, IsList = true, UrlPlaceholder = "https://docs.yandex.ru/...\nhttps://docs.yandex.ru/..." },
            new TransportInfo { Key = "boards", Label = "Доски", UrlLabel = "Ссылка на доску", UrlRequired = true, UrlPlaceholder = "https://..." },
            new TransportInfo { Key = "mailru", Label = "Mail.ru", UrlLabel = "Ссылка на документ", UrlRequired = true, UrlPlaceholder = "https://..." },
            new TransportInfo { Key = "cupsonline", Label = "Cups.online", UrlLabel = "Ссылка на комнату", UrlRequired = true, UrlPlaceholder = "https://..." },
            new TransportInfo { Key = "avito", Label = "Avito", UrlLabel = "Ссылка на объявление", UrlRequired = true, UrlPlaceholder = "https://..." },
            new TransportInfo { Key = "oneme", Label = "MAX", UrlLabel = "Ссылка на документ (необязательно)", UrlRequired = false, NeedsToken = true, NeedsUid = true, UrlPlaceholder = "http://#" },
            new TransportInfo { Key = "ok", Label = "OK", UrlLabel = "Ссылка (необязательно)", UrlRequired = false, NeedsListen = true, NeedsKey = true, UrlPlaceholder = "" },
            new TransportInfo { Key = "direct", Label = "Direct (локальный)", UrlLabel = "Адрес прослушивания (host:port)", UrlRequired = true, UrlPlaceholder = "127.0.0.1:18080" },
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
            if (info.IsList)
            {
                var docs = (p.DocUrls ?? new List<string>()).Select(x => (x ?? "").Trim()).Where(x => x.Length > 0).ToList();
                if (docs.Count < 2) return "Нужно минимум две ссылки на документы";
            }
            else if (info.UrlRequired && string.IsNullOrWhiteSpace(p.Url)) return "Поле «" + info.UrlLabel + "» обязательно";
            if (info.NeedsToken && string.IsNullOrWhiteSpace(p.Token)) return "Укажите токен MAX";
            if (info.NeedsUid)
            {
                long uid;
                if (string.IsNullOrWhiteSpace(p.Uid) || !long.TryParse(p.Uid.Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out uid) || uid < 0)
                    return "Укажите числовой UID";
            }
            if (info.NeedsListen && string.IsNullOrWhiteSpace(p.Listen)) return "Укажите адрес прослушивания";
            if (info.NeedsKey && string.IsNullOrWhiteSpace(p.KeyToken)) return "Укажите ключ";
            return null;
        }

        public static string BuildGoProfileJson(ProfileRecord p, ServerRecord server, bool includeEgress)
        {
            var dict = new Dictionary<string, object>();
            var t = p.Transport ?? "";
            var info = Find(t);
            if (!string.IsNullOrWhiteSpace(p.Name)) dict["name"] = p.Name.Trim();
            dict["transport"] = t;
            if (info.IsList)
            {
                var docs = (p.DocUrls ?? new List<string>()).Select(x => (x ?? "").Trim()).Where(x => x.Length > 0).ToList();
                dict["doc_urls"] = docs;
            }
            else if (!string.IsNullOrWhiteSpace(p.Url))
            {
                dict["url"] = p.Url.Trim();
            }
            if (t == "direct")
            {
                if (!dict.ContainsKey("url")) dict["url"] = "http://#";
                var listen = !string.IsNullOrWhiteSpace(p.Listen) ? p.Listen.Trim() : (p.Url ?? "").Trim();
                dict["params"] = new Dictionary<string, object> { { "listen", listen } };
            }
            else if (t == "ok")
            {
                var prm = new Dictionary<string, object> { { "listen", (p.Listen ?? "").Trim() } };
                if (!string.IsNullOrWhiteSpace(p.KeyToken)) prm["secret"] = p.KeyToken.Trim();
                dict["params"] = prm;
            }
            else if (t == "oneme")
            {
                dict["max_token"] = (p.Token ?? "").Trim();
                long uid;
                if (long.TryParse((p.Uid ?? "").Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out uid)) dict["max_uid"] = uid;
                if (string.IsNullOrWhiteSpace(p.Url)) dict["url"] = "http://#";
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
            if (server == null) return "сервер не настроен";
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
            if (url.StartsWith("http://#", StringComparison.OrdinalIgnoreCase)) return "локальная привязка";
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
            return "ссылка скрыта";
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
                case "yandex":
                case "vyandex": return "Документ Яндекс";
                case "yandex_multistream": return "Документы Яндекс";
                case "boards": return "Доска";
                case "mailru": return "Документ Mail.ru";
                case "cupsonline": return "Комната Cups.online";
                case "avito": return "Объявление Avito";
                case "oneme": return "MAX";
                case "ok": return "OK";
                case "direct": return "Локальный выход";
                case "bitrix": return "Доска Bitrix24";
                case "pruffme": return "Комната Pruffme";
                case "bitrix-call": return "Звонок Bitrix24";
                default: return Find(p.Transport).UrlLabel;
            }
        }

        public static string RoomSummary(ProfileRecord p)
        {
            if (p == null) return "";
            var info = Find(p.Transport);
            if (info.IsList)
            {
                var docs = (p.DocUrls ?? new List<string>()).Where(x => !string.IsNullOrWhiteSpace(x)).ToList();
                if (docs.Count == 0) return "документы не заданы";
                return DisplayUrl(docs[0]) + (docs.Count > 1 ? "  +" + (docs.Count - 1).ToString(CultureInfo.InvariantCulture) : "");
            }
            if (p.Transport == "oneme") return "токен скрыт  ·  UID " + (p.Uid ?? "");
            if (p.Transport == "ok") return (p.Listen ?? "listen не задан");
            if (p.Transport == "direct") return (string.IsNullOrWhiteSpace(p.Listen) ? (p.Url ?? "listen не задан") : p.Listen);
            return DisplayUrl(p.Url);
        }
    }
}
