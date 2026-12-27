using System;
using System.Collections;
using System.Collections.Generic;
using System.Globalization;
using System.Text;
using System.Web.Script.Serialization;

namespace OpenFluxRelay
{
    public static class JsonUtil
    {
        public static JavaScriptSerializer Serializer()
        {
            var s = new JavaScriptSerializer();
            s.MaxJsonLength = int.MaxValue;
            s.RecursionLimit = 100;
            return s;
        }

        public static string Serialize(object value)
        {
            return Serializer().Serialize(value);
        }

        public static Dictionary<string, object> ParseObject(string json)
        {
            if (string.IsNullOrWhiteSpace(json)) return null;
            try
            {
                return Serializer().Deserialize<Dictionary<string, object>>(json);
            }
            catch
            {
                return null;
            }
        }

        public static string GetString(Dictionary<string, object> obj, string key)
        {
            if (obj == null || !obj.ContainsKey(key) || obj[key] == null) return "";
            return Convert.ToString(obj[key], CultureInfo.InvariantCulture) ?? "";
        }

        public static bool GetBool(Dictionary<string, object> obj, string key)
        {
            if (obj == null || !obj.ContainsKey(key) || obj[key] == null) return false;
            var v = obj[key];
            if (v is bool) return (bool)v;
            bool b;
            return bool.TryParse(Convert.ToString(v, CultureInfo.InvariantCulture), out b) && b;
        }

        public static int GetInt(Dictionary<string, object> obj, string key, int fallback = 0)
        {
            if (obj == null || !obj.ContainsKey(key) || obj[key] == null) return fallback;
            try { return Convert.ToInt32(obj[key], CultureInfo.InvariantCulture); }
            catch { return fallback; }
        }

        public static IEnumerable<Dictionary<string, object>> GetObjectList(Dictionary<string, object> obj, string key)
        {
            if (obj == null || !obj.ContainsKey(key) || obj[key] == null) yield break;
            var list = obj[key] as IEnumerable;
            if (list == null) yield break;
            foreach (var item in list)
            {
                var d = item as Dictionary<string, object>;
                if (d != null) yield return d;
            }
        }

        public static List<string> GetStringList(Dictionary<string, object> obj, string key)
        {
            var result = new List<string>();
            if (obj == null || !obj.ContainsKey(key) || obj[key] == null) return result;
            var list = obj[key] as IEnumerable;
            if (list == null) return result;
            foreach (var item in list)
            {
                if (item != null) result.Add(Convert.ToString(item, CultureInfo.InvariantCulture) ?? "");
            }
            return result;
        }
    }

    public class ServerRecord
    {
        public string Id { get; set; }
        public string Domain { get; set; }
        public string Host { get; set; }
        public string NaiveUri { get; set; }
        public string SiteUrl { get; set; }
        public string CaddyMode { get; set; }
        public string CreatedAt { get; set; }
    }

    public class ProfileRecord
    {
        public string Id { get; set; }
        public string Name { get; set; }
        public string Transport { get; set; }
        public string Url { get; set; }
        public string Token { get; set; }
        public string Uid { get; set; }
        public string Session { get; set; }
        public string Tokens { get; set; }
        public string Listen { get; set; }
        public string KeyToken { get; set; }
        public List<string> DocUrls { get; set; }
        public string Egress { get; set; }
        public string ServerId { get; set; }
        public string CreatedAt { get; set; }

        public ProfileRecord()
        {
            DocUrls = new List<string>();
            Egress = "pc";
        }

        public string TransportDisplayName
        {
            get { return TransportCatalog.LabelFor(Transport); }
        }
    }

    public class StoreData
    {
        public int Version { get; set; }
        public List<ProfileRecord> Profiles { get; set; }
        public List<ServerRecord> Servers { get; set; }
        public string SelectedProfileId { get; set; }

        public StoreData()
        {
            Version = 1;
            Profiles = new List<ProfileRecord>();
            Servers = new List<ServerRecord>();
        }
    }

    public class ServerForm
    {
        public string Host { get; set; }
        public string Port { get; set; }
        public string User { get; set; }
        public string KeyPath { get; set; }
        public string Domain { get; set; }

        public ServerForm()
        {
            Port = "22";
            User = "root";
            Host = "";
            KeyPath = "";
            Domain = "";
        }
    }

    public class ProvisionCheck
    {
        public string Name { get; set; }
        public bool OK { get; set; }
        public string Detail { get; set; }
    }

    public class ProvisionConflict
    {
        public string Protocol { get; set; }
        public string Address { get; set; }
        public string Process { get; set; }
        public string Detail { get; set; }
    }

    public class ProvisionPlan
    {
        public bool Ready { get; set; }
        public bool DryRun { get; set; }
        public string Domain { get; set; }
        public string ServerAddr { get; set; }
        public string OS { get; set; }
        public string Arch { get; set; }
        public string TemplateID { get; set; }
        public bool Existing { get; set; }
        public string CaddyMode { get; set; }
        public string CaddyVersion { get; set; }
        public string CaddyConfigPath { get; set; }
        public string CaddyService { get; set; }
        public bool CaddyForwardProxy { get; set; }
        public bool CaddyHTTP3 { get; set; }
        public string SSHHostKey { get; set; }
        public List<ProvisionCheck> Checks { get; set; }
        public List<ProvisionConflict> Conflicts { get; set; }
        public List<string> Diagnostics { get; set; }
        public List<string> Steps { get; set; }
        public string BackupDir { get; set; }
        public string GeneratedAt { get; set; }

        public ProvisionPlan()
        {
            Checks = new List<ProvisionCheck>();
            Conflicts = new List<ProvisionConflict>();
            Diagnostics = new List<string>();
            Steps = new List<string>();
        }
    }

    public class ProvisionApply
    {
        public bool OK { get; set; }
        public string Action { get; set; }
        public bool DryRun { get; set; }
        public string Message { get; set; }
        public string Domain { get; set; }
        public string SiteURL { get; set; }
        public string BackupDir { get; set; }
        public List<string> Restored { get; set; }
        public List<string> Removed { get; set; }
        public List<ProvisionCheck> Checks { get; set; }
        public string NaiveUri { get; set; }
        public string AccessPath { get; set; }
        public ProvisionPlan Plan { get; set; }

        public ProvisionApply()
        {
            Restored = new List<string>();
            Removed = new List<string>();
            Checks = new List<ProvisionCheck>();
        }
    }

    public class ProvisionRunResult
    {
        public int ExitCode { get; set; }
        public ProvisionPlan Plan { get; set; }
        public ProvisionApply Apply { get; set; }
        public string Error { get; set; }
    }

    public class SingBoxInfo
    {
        public bool Installed { get; set; }
        public string Platform { get; set; }
        public string Version { get; set; }
        public string Dir { get; set; }
        public string BinaryPath { get; set; }
        public string LibCronetPath { get; set; }
        public bool Cached { get; set; }
        public string Error { get; set; }
    }

    public class ClientLinkResult
    {
        public bool Available { get; set; }
        public string Link { get; set; }
        public string Reason { get; set; }
    }

    public class ExitEvent
    {
        public string Event { get; set; }
        public string Mode { get; set; }
        public string Transport { get; set; }
        public string Egress { get; set; }
        public string Message { get; set; }
    }

    public enum ExitState
    {
        Stopped,
        Starting,
        Running,
        Stopping,
        Error
    }
}
