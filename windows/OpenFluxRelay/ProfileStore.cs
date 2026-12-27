using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Security.AccessControl;
using System.Security.Cryptography;
using System.Security.Principal;
using System.Text;

namespace OpenFluxRelay
{
    public class ProfileStore
    {
        private static readonly byte[] Entropy = Encoding.UTF8.GetBytes("OpenFluxRelay.Gui.Store.v1");
        public string DataDir { get; private set; }
        public string FilePath { get; private set; }
        public StoreData Data { get; private set; }

        public ProfileStore(string dataDir = null)
        {
            DataDir = string.IsNullOrWhiteSpace(dataDir) ? ResolveDataDir() : dataDir;
            FilePath = Path.Combine(DataDir, "state.bin");
            Data = new StoreData();
            Directory.CreateDirectory(DataDir);
            try { ProtectDirectory(DataDir); } catch { }
            Load();
        }

        public static string ResolveDataDir()
        {
            var env = Environment.GetEnvironmentVariable("OPENFLUX_RELAY_GUI_DATA_DIR");
            if (!string.IsNullOrWhiteSpace(env)) return env;
            var baseDir = Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData);
            if (string.IsNullOrWhiteSpace(baseDir)) baseDir = Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData);
            return Path.Combine(baseDir, "OpenFluxRelay", "gui");
        }

        private void Load()
        {
            if (!File.Exists(FilePath)) return;
            try
            {
                var encrypted = File.ReadAllBytes(FilePath);
                var plain = ProtectedData.Unprotect(encrypted, Entropy, DataProtectionScope.CurrentUser);
                var json = Encoding.UTF8.GetString(plain);
                var data = JsonUtil.Serializer().Deserialize<StoreData>(json);
                if (data != null)
                {
                    if (data.Profiles == null) data.Profiles = new List<ProfileRecord>();
                    if (data.Servers == null) data.Servers = new List<ServerRecord>();
                    foreach (var p in data.Profiles)
                    {
                        if (p.DocUrls == null) p.DocUrls = new List<string>();
                        if (string.IsNullOrEmpty(p.Egress)) p.Egress = "pc";
                    }
                    Data = data;
                }
            }
            catch
            {
                try
                {
                    var backup = FilePath + ".unreadable-" + DateTime.UtcNow.ToString("yyyyMMddHHmmss");
                    if (!File.Exists(backup)) File.Move(FilePath, backup);
                }
                catch { }
                Data = new StoreData();
            }
        }

        public void Save()
        {
            Directory.CreateDirectory(DataDir);
            var json = JsonUtil.Serialize(Data);
            var plain = Encoding.UTF8.GetBytes(json);
            var encrypted = ProtectedData.Protect(plain, Entropy, DataProtectionScope.CurrentUser);
            var tmp = FilePath + ".tmp-" + Guid.NewGuid().ToString("N");
            File.WriteAllBytes(tmp, encrypted);
            try { ProtectFile(tmp); } catch { }
            if (File.Exists(FilePath))
            {
                try
                {
                    File.Replace(tmp, FilePath, null);
                }
                catch
                {
                    File.Delete(FilePath);
                    File.Move(tmp, FilePath);
                }
            }
            else
            {
                File.Move(tmp, FilePath);
            }
        }

        public ProfileRecord AddOrUpdateProfile(ProfileRecord profile)
        {
            if (profile == null) throw new ArgumentNullException("profile");
            if (string.IsNullOrWhiteSpace(profile.Id)) profile.Id = Guid.NewGuid().ToString("N");
            if (string.IsNullOrWhiteSpace(profile.CreatedAt)) profile.CreatedAt = DateTime.UtcNow.ToString("o");
            var idx = Data.Profiles.FindIndex(x => x.Id == profile.Id);
            if (idx >= 0) Data.Profiles[idx] = profile; else Data.Profiles.Add(profile);
            Data.SelectedProfileId = profile.Id;
            Save();
            return profile;
        }

        public ProfileRecord RemoveProfile(string id)
        {
            var idx = Data.Profiles.FindIndex(x => x.Id == id);
            if (idx < 0) return null;
            var p = Data.Profiles[idx];
            Data.Profiles.RemoveAt(idx);
            if (Data.SelectedProfileId == id) Data.SelectedProfileId = Data.Profiles.Count > 0 ? Data.Profiles[0].Id : null;
            Save();
            return p;
        }

        public void SelectProfile(string id)
        {
            if (Data.SelectedProfileId == id) return;
            Data.SelectedProfileId = id;
            Save();
        }

        public ServerRecord AddOrUpdateServer(string domain, string host, string naiveUri, string siteUrl, string caddyMode)
        {
            var existing = Data.Servers.FirstOrDefault(x => string.Equals(x.Domain, domain, StringComparison.OrdinalIgnoreCase));
            if (existing == null)
            {
                existing = new ServerRecord { Id = Guid.NewGuid().ToString("N"), Domain = domain, CreatedAt = DateTime.UtcNow.ToString("o") };
                Data.Servers.Add(existing);
            }
            existing.Host = host ?? existing.Host;
            existing.NaiveUri = naiveUri ?? existing.NaiveUri;
            existing.SiteUrl = siteUrl ?? existing.SiteUrl;
            existing.CaddyMode = caddyMode ?? existing.CaddyMode;
            Save();
            return existing;
        }

        public ServerRecord FindServer(string id)
        {
            if (string.IsNullOrEmpty(id)) return null;
            return Data.Servers.FirstOrDefault(x => x.Id == id);
        }

        public ProfileRecord SelectedProfile
        {
            get
            {
                if (Data.Profiles.Count == 0) return null;
                var p = Data.Profiles.FirstOrDefault(x => x.Id == Data.SelectedProfileId);
                return p ?? Data.Profiles[0];
            }
        }

        private static void ProtectDirectory(string dir)
        {
            var info = new DirectoryInfo(dir);
            var sec = info.GetAccessControl();
            var user = WindowsIdentity.GetCurrent().User;
            if (user == null) return;
            sec.SetAccessRuleProtection(true, false);
            sec.ResetAccessRule(new FileSystemAccessRule(user, FileSystemRights.FullControl,
                InheritanceFlags.ContainerInherit | InheritanceFlags.ObjectInherit, PropagationFlags.None, AccessControlType.Allow));
            info.SetAccessControl(sec);
        }

        private static void ProtectFile(string path)
        {
            var info = new FileInfo(path);
            var sec = info.GetAccessControl();
            var user = WindowsIdentity.GetCurrent().User;
            if (user == null) return;
            sec.SetAccessRuleProtection(true, false);
            sec.ResetAccessRule(new FileSystemAccessRule(user, FileSystemRights.FullControl, AccessControlType.Allow));
            info.SetAccessControl(sec);
        }
    }
}
