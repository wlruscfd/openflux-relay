using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Text;
using System.Text.RegularExpressions;
using System.Threading;
using System.Threading.Tasks;

namespace OpenFluxRelay
{
    public interface IExitSession : IDisposable
    {
        int ProcessId { get; }
        bool HasExited { get; }
        int ExitCode { get; }
        Task SendStopAsync();
        void Terminate();
        Task WaitForExitAsync();
    }

    public interface IRelayBackend
    {
        string CliPath { get; }
        Task<ClientLinkResult> GetClientLinkAsync(string profileJson, CancellationToken ct);
        Task<ProvisionRunResult> ProvisionPlanAsync(ServerForm form, CancellationToken ct);
        Task<ProvisionRunResult> ProvisionApplyAsync(ServerForm form, CancellationToken ct);
        Task<SingBoxInfo> SingBoxStatusAsync(CancellationToken ct);
        Task<SingBoxInfo> SingBoxInstallAsync(CancellationToken ct);
        Task<IExitSession> StartExitAsync(string startRequestJson, Action<ExitEvent> onEvent, Action<int> onExit, CancellationToken ct);
    }

    public static class Redaction
    {
        private static readonly Regex QuicUri = new Regex(@"(?i)\b(naive\+quic|quic)://[^\s""']+", RegexOptions.Compiled);
        private static readonly Regex OpenFluxUri = new Regex(@"(?i)\bopenflux://[^\s""']+", RegexOptions.Compiled);
        private static readonly Regex KeyValue = new Regex(@"(?i)\b(token|password|secret|key_token|max_token|naive_link|session|tokens)\s*[=:]\s*[^\s,;""']+", RegexOptions.Compiled);
        private static readonly Regex QuerySecret = new Regex(@"(?i)([?&](?:token|key|secret|password)=)[^&\s]+", RegexOptions.Compiled);

        public static string Clean(string text)
        {
            if (string.IsNullOrEmpty(text)) return "";
            var s = QuicUri.Replace(text, "$1://[redacted]");
            s = OpenFluxUri.Replace(s, "openflux://[redacted]");
            s = QuerySecret.Replace(s, "$1[redacted]");
            s = KeyValue.Replace(s, "$1=[redacted]");
            return s;
        }

        public static string FirstLine(string text, int max = 500)
        {
            if (string.IsNullOrEmpty(text)) return "";
            var line = text.Replace("\r", "").Split('\n').FirstOrDefault(x => !string.IsNullOrWhiteSpace(x));
            if (line == null) return "";
            line = line.Trim();
            if (line.Length > max) line = line.Substring(0, max - 3) + "...";
            return Clean(line);
        }
    }

    public class CliExitSession : IExitSession
    {
        private readonly Process _process;
        private readonly JobObject _job;
        private readonly StreamWriter _stdin;
        private readonly TaskCompletionSource<int> _exited = new TaskCompletionSource<int>();
        private readonly TaskCompletionSource<bool> _completed = new TaskCompletionSource<bool>();
        private int _stopSent;

        internal CliExitSession(Process process, JobObject job, Action<ExitEvent> onEvent, Action<int> onExit)
        {
            _process = process;
            _job = job;
            _stdin = new StreamWriter(process.StandardInput.BaseStream, new UTF8Encoding(false)) { AutoFlush = true };
            _process.Exited += (s, e) =>
            {
                try
                {
                    _exited.TrySetResult(_process.HasExited ? _process.ExitCode : -1);
                }
                catch
                {
                    _exited.TrySetResult(-1);
                }
            };
            var stdoutTask = ReadStdoutAsync(onEvent);
            var stderrTask = ReadStderrAsync(onEvent);
            Task.Run(async () =>
            {
                int code = -1;
                try
                {
                    code = await _exited.Task.ConfigureAwait(false);
                    try { await Task.WhenAll(stdoutTask, stderrTask).ConfigureAwait(false); } catch { }
                }
                finally
                {
                    try { if (_job != null) _job.Dispose(); } catch { }
                    try { onExit(code); } catch { }
                    _completed.TrySetResult(true);
                }
            });
        }

        private async Task ReadStdoutAsync(Action<ExitEvent> onEvent)
        {
            try
            {
                string line;
                while ((line = await _process.StandardOutput.ReadLineAsync().ConfigureAwait(false)) != null)
                {
                    if (string.IsNullOrWhiteSpace(line)) continue;
                    var obj = JsonUtil.ParseObject(line);
                    if (obj == null)
                    {
                        if (onEvent != null) onEvent(new ExitEvent { Event = "log", Message = Redaction.Clean(line) });
                        continue;
                    }
                    var ev = new ExitEvent
                    {
                        Event = JsonUtil.GetString(obj, "event"),
                        Mode = JsonUtil.GetString(obj, "mode"),
                        Transport = JsonUtil.GetString(obj, "transport"),
                        Egress = JsonUtil.GetString(obj, "egress"),
                        Message = Redaction.Clean(JsonUtil.GetString(obj, "message"))
                    };
                    if (onEvent != null) onEvent(ev);
                }
            }
            catch { }
        }

        private async Task ReadStderrAsync(Action<ExitEvent> onEvent)
        {
            try
            {
                string line;
                while ((line = await _process.StandardError.ReadLineAsync().ConfigureAwait(false)) != null)
                {
                    if (string.IsNullOrWhiteSpace(line)) continue;
                    if (onEvent != null) onEvent(new ExitEvent { Event = "log", Message = "stderr: " + Redaction.Clean(line) });
                }
            }
            catch { }
        }

        public int ProcessId { get { return _process.Id; } }
        public bool HasExited
        {
            get
            {
                try { return _process.HasExited; } catch { return true; }
            }
        }
        public int ExitCode
        {
            get
            {
                try { return _process.ExitCode; } catch { return -1; }
            }
        }

        internal void WriteStart(string requestJson)
        {
            _stdin.Write(requestJson);
            _stdin.Write("\n");
            _stdin.Flush();
        }

        public async Task SendStopAsync()
        {
            if (Interlocked.Exchange(ref _stopSent, 1) != 0) return;
            try
            {
                await Task.Run(() =>
                {
                    _stdin.Write("{\"command\":\"stop\"}\n");
                    _stdin.Flush();
                }).ConfigureAwait(false);
            }
            catch { }
        }

        public void Terminate()
        {
            try { if (_job != null && _job.IsValid) _job.Terminate(); } catch { }
            try { if (!_process.HasExited) _process.Kill(); } catch { }
        }

        public Task WaitForExitAsync()
        {
            return _completed.Task;
        }

        public void Dispose()
        {
            try { _stdin.Dispose(); } catch { }
            try { if (_job != null) _job.Dispose(); } catch { }
            try { _process.Dispose(); } catch { }
        }
    }

    public class CliRelayBackend : IRelayBackend
    {
        public string CliPath { get; private set; }
        public string KnownHostsPath { get; private set; }

        public CliRelayBackend(string cliPath = null, string knownHostsPath = null)
        {
            CliPath = ResolveCliPath(cliPath);
            var userProfile = Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
            KnownHostsPath = !string.IsNullOrWhiteSpace(knownHostsPath)
                ? knownHostsPath
                : Path.Combine(userProfile, ".ssh", "known_hosts");
        }

        public static string ResolveCliPath(string explicitPath)
        {
            var candidates = new List<string>();
            if (!string.IsNullOrWhiteSpace(explicitPath)) candidates.Add(explicitPath);
            var env = Environment.GetEnvironmentVariable("OPENFLUX_RELAY_CLI");
            if (!string.IsNullOrWhiteSpace(env)) candidates.Add(env);
            var baseDir = AppDomain.CurrentDomain.BaseDirectory;
            candidates.Add(Path.Combine(baseDir, "openflux-relay.exe"));
            candidates.Add(Path.Combine(baseDir, "bin", "openflux-relay.exe"));
            foreach (var c in candidates)
            {
                if (!string.IsNullOrWhiteSpace(c) && File.Exists(c)) return Path.GetFullPath(c);
            }
            throw new FileNotFoundException("openflux-relay.exe не найден рядом с интерфейсом (ожидается " + Path.Combine(baseDir, "openflux-relay.exe") + ")");
        }

        private static ProcessStartInfo NewStartInfo(string cliPath, string args)
        {
            var psi = new ProcessStartInfo
            {
                FileName = cliPath,
                Arguments = args,
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardInput = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true,
                StandardOutputEncoding = new UTF8Encoding(false),
                StandardErrorEncoding = new UTF8Encoding(false),
                WorkingDirectory = Path.GetDirectoryName(cliPath) ?? Environment.CurrentDirectory
            };
            return psi;
        }

        private class RunResult
        {
            public int ExitCode = -1;
            public string StdOut = "";
            public string StdErr = "";
            public bool TimedOut;
            public string Error;
        }

        private async Task<RunResult> RunAsync(string args, string stdinText, int timeoutMs, CancellationToken ct)
        {
            var result = new RunResult();
            if (!File.Exists(CliPath))
            {
                result.Error = "openflux-relay.exe не найден: " + CliPath;
                return result;
            }
            Process p = new Process { StartInfo = NewStartInfo(CliPath, args), EnableRaisingEvents = true };
            using (p)
            {
                try { p.Start(); }
                catch (Exception ex)
                {
                    result.Error = "Не удалось запустить openflux-relay: " + Redaction.Clean(ex.Message);
                    return result;
                }
                var tcs = new TaskCompletionSource<int>();
                p.Exited += (s, e) =>
                {
                    try { tcs.TrySetResult(p.ExitCode); } catch { tcs.TrySetResult(-1); }
                };
                try { if (p.HasExited) tcs.TrySetResult(p.ExitCode); } catch { }
                Task<string> outTask = p.StandardOutput.ReadToEndAsync();
                Task<string> errTask = p.StandardError.ReadToEndAsync();
                if (stdinText != null)
                {
                    try
                    {
                        using (var sw = new StreamWriter(p.StandardInput.BaseStream, new UTF8Encoding(false)) { AutoFlush = true })
                        {
                            sw.Write(stdinText);
                        }
                    }
                    catch (Exception ex) { result.Error = Redaction.Clean(ex.Message); }
                }
                else
                {
                    try { p.StandardInput.Close(); } catch { }
                }
                var exitTask = tcs.Task;
                var timeoutTask = Task.Delay(Math.Max(1000, timeoutMs), ct);
                var finished = await Task.WhenAny(exitTask, timeoutTask).ConfigureAwait(false);
                if (finished != exitTask)
                {
                    result.TimedOut = !ct.IsCancellationRequested;
                    try { if (!p.HasExited) p.Kill(); } catch { }
                    try { await Task.WhenAny(exitTask, Task.Delay(2000)).ConfigureAwait(false); } catch { }
                    if (ct.IsCancellationRequested) result.Error = "Операция отменена";
                    else if (result.TimedOut) result.Error = "Команда openflux-relay превысила время ожидания";
                }
                try { result.ExitCode = exitTask.IsCompleted ? exitTask.Result : -1; } catch { result.ExitCode = -1; }
                try { result.StdOut = await outTask.ConfigureAwait(false); } catch { }
                try { result.StdErr = await errTask.ConfigureAwait(false); } catch { }
            }
            return result;
        }

        public async Task<ClientLinkResult> GetClientLinkAsync(string profileJson, CancellationToken ct)
        {
            try
            {
                var r = await RunAsync("client-link --profile -", profileJson, 15000, ct).ConfigureAwait(false);
                var obj = JsonUtil.ParseObject(r.StdOut);
                if (obj == null)
                    return new ClientLinkResult { Available = false, Reason = Redaction.FirstLine(r.Error ?? r.StdErr) };
                var res = new ClientLinkResult
                {
                    Available = JsonUtil.GetBool(obj, "available"),
                    Link = JsonUtil.GetString(obj, "link"),
                    Reason = Redaction.Clean(JsonUtil.GetString(obj, "reason"))
                };
                if (!res.Available && string.IsNullOrEmpty(res.Reason))
                    res.Reason = Redaction.FirstLine(r.StdErr, 300);
                if (!res.Available) res.Link = "";
                return res;
            }
            catch (Exception ex)
            {
                return new ClientLinkResult { Available = false, Reason = Redaction.Clean(ex.Message) };
            }
        }

        private static string QuoteArg(string value)
        {
            value = value ?? "";
            if (value.Length > 0 && value.IndexOfAny(new[] { ' ', '\t', '"' }) < 0) return value;
            var sb = new StringBuilder();
            sb.Append('"');
            int backslashes = 0;
            foreach (char c in value)
            {
                if (c == '\\') { backslashes++; continue; }
                if (c == '"')
                {
                    sb.Append('\\', backslashes * 2 + 1);
                    sb.Append('"');
                    backslashes = 0;
                    continue;
                }
                if (backslashes > 0) { sb.Append('\\', backslashes); backslashes = 0; }
                sb.Append(c);
            }
            sb.Append('\\', backslashes * 2);
            sb.Append('"');
            return sb.ToString();
        }

        private string BuildProvisionArgs(string action, ServerForm form)
        {
            var parts = new List<string> { "provision", action == "apply" ? "--apply" : "--plan" };
            parts.Add("--server"); parts.Add(QuoteArg((form.Host ?? "").Trim()));
            parts.Add("--domain"); parts.Add(QuoteArg((form.Domain ?? "").Trim()));
            parts.Add("--ssh-user"); parts.Add(QuoteArg(string.IsNullOrWhiteSpace(form.User) ? "root" : form.User.Trim()));
            parts.Add("--ssh-port"); parts.Add(QuoteArg(string.IsNullOrWhiteSpace(form.Port) ? "22" : form.Port.Trim()));
            if (!string.IsNullOrWhiteSpace(form.KeyPath))
            {
                parts.Add("--ssh-key"); parts.Add(QuoteArg(form.KeyPath.Trim()));
            }
            parts.Add("--known-hosts"); parts.Add(QuoteArg(KnownHostsPath));
            return string.Join(" ", parts);
        }

        private static List<ProvisionCheck> ParseChecks(Dictionary<string, object> obj)
        {
            var list = new List<ProvisionCheck>();
            foreach (var c in JsonUtil.GetObjectList(obj, "checks"))
            {
                list.Add(new ProvisionCheck
                {
                    Name = JsonUtil.GetString(c, "name"),
                    OK = JsonUtil.GetBool(c, "ok"),
                    Detail = Redaction.Clean(JsonUtil.GetString(c, "detail"))
                });
            }
            return list;
        }

        private static ProvisionPlan ParsePlan(Dictionary<string, object> obj)
        {
            if (obj == null) return null;
            var p = new ProvisionPlan
            {
                Ready = JsonUtil.GetBool(obj, "ready"),
                DryRun = JsonUtil.GetBool(obj, "dry_run"),
                Domain = JsonUtil.GetString(obj, "domain"),
                ServerAddr = JsonUtil.GetString(obj, "server_addr"),
                OS = JsonUtil.GetString(obj, "os"),
                Arch = JsonUtil.GetString(obj, "arch"),
                TemplateID = JsonUtil.GetString(obj, "template_id"),
                Existing = JsonUtil.GetBool(obj, "existing"),
                CaddyMode = JsonUtil.GetString(obj, "caddy_mode"),
                CaddyVersion = JsonUtil.GetString(obj, "caddy_version"),
                CaddyConfigPath = JsonUtil.GetString(obj, "caddy_config_path"),
                CaddyService = JsonUtil.GetString(obj, "caddy_service"),
                CaddyForwardProxy = JsonUtil.GetBool(obj, "caddy_forward_proxy"),
                CaddyHTTP3 = JsonUtil.GetBool(obj, "caddy_http3"),
                SSHHostKey = JsonUtil.GetString(obj, "ssh_host_key"),
                BackupDir = JsonUtil.GetString(obj, "backup_dir"),
                GeneratedAt = JsonUtil.GetString(obj, "generated_at"),
                Checks = ParseChecks(obj),
                Diagnostics = JsonUtil.GetStringList(obj, "diagnostics").Select(Redaction.Clean).ToList(),
                Steps = JsonUtil.GetStringList(obj, "steps").Select(Redaction.Clean).ToList()
            };
            foreach (var c in JsonUtil.GetObjectList(obj, "conflicts"))
            {
                p.Conflicts.Add(new ProvisionConflict
                {
                    Protocol = JsonUtil.GetString(c, "protocol"),
                    Address = JsonUtil.GetString(c, "address"),
                    Process = JsonUtil.GetString(c, "process"),
                    Detail = Redaction.Clean(JsonUtil.GetString(c, "detail"))
                });
            }
            return p;
        }

        private static ProvisionApply ParseApply(Dictionary<string, object> obj)
        {
            if (obj == null) return null;
            var a = new ProvisionApply
            {
                OK = JsonUtil.GetBool(obj, "ok"),
                Action = JsonUtil.GetString(obj, "action"),
                DryRun = JsonUtil.GetBool(obj, "dry_run"),
                Message = Redaction.Clean(JsonUtil.GetString(obj, "message")),
                Domain = JsonUtil.GetString(obj, "domain"),
                SiteURL = JsonUtil.GetString(obj, "site_url"),
                BackupDir = JsonUtil.GetString(obj, "backup_dir"),
                Restored = JsonUtil.GetStringList(obj, "restored"),
                Removed = JsonUtil.GetStringList(obj, "removed"),
                AccessPath = JsonUtil.GetString(obj, "access_path"),
                Checks = ParseChecks(obj)
            };
            if (obj.ContainsKey("profile") && obj["profile"] is Dictionary<string, object>)
            {
                var prof = obj["profile"] as Dictionary<string, object>;
                a.NaiveUri = JsonUtil.GetString(prof, "uri");
            }
            if (obj.ContainsKey("plan") && obj["plan"] is Dictionary<string, object>)
                a.Plan = ParsePlan(obj["plan"] as Dictionary<string, object>);
            return a;
        }

        public async Task<ProvisionRunResult> ProvisionPlanAsync(ServerForm form, CancellationToken ct)
        {
            var result = new ProvisionRunResult();
            if (!File.Exists(KnownHostsPath))
            {
                result.Error = "Файл known_hosts не найден: " + KnownHostsPath + ". Добавьте проверенный ключ сервера (strict SSH host key).";
                return result;
            }
            var run = await RunAsync(BuildProvisionArgs("plan", form), "", 180000, ct).ConfigureAwait(false);
            result.ExitCode = run.ExitCode;
            var obj = JsonUtil.ParseObject(run.StdOut);
            if (obj != null && obj.ContainsKey("ready")) result.Plan = ParsePlan(obj);
            if (!string.IsNullOrEmpty(run.Error)) result.Error = run.Error;
            else if (run.ExitCode != 0)
            {
                var err = Redaction.FirstLine(run.StdErr);
                if (string.IsNullOrEmpty(err) && result.Plan != null)
                {
                    if (result.Plan.Diagnostics.Count > 0) err = string.Join("; ", result.Plan.Diagnostics);
                    else err = "Проверка выявила проблемы";
                }
                result.Error = err;
            }
            if (result.Plan != null && result.Plan.Checks.Count > 0)
            {
                var failed = result.Plan.Checks.Where(c => !c.OK).Select(c => c.Detail).Where(x => !string.IsNullOrWhiteSpace(x)).ToList();
                if (failed.Count > 0 && string.IsNullOrEmpty(result.Error)) result.Error = string.Join("; ", failed);
            }
            return result;
        }

        public async Task<ProvisionRunResult> ProvisionApplyAsync(ServerForm form, CancellationToken ct)
        {
            var result = new ProvisionRunResult();
            if (!File.Exists(KnownHostsPath))
            {
                result.Error = "Файл known_hosts не найден: " + KnownHostsPath + ". Добавьте проверенный ключ сервера (strict SSH host key).";
                return result;
            }
            var run = await RunAsync(BuildProvisionArgs("apply", form), "", 900000, ct).ConfigureAwait(false);
            result.ExitCode = run.ExitCode;
            var obj = JsonUtil.ParseObject(run.StdOut);
            if (obj != null)
            {
                if (obj.ContainsKey("action")) result.Apply = ParseApply(obj);
                else if (obj.ContainsKey("ready")) result.Plan = ParsePlan(obj);
            }
            if (!string.IsNullOrEmpty(run.Error)) result.Error = run.Error;
            else if (run.ExitCode != 0)
            {
                var err = Redaction.FirstLine(run.StdErr);
                if (result.Apply != null && !string.IsNullOrEmpty(result.Apply.Message)) err = result.Apply.Message;
                if (string.IsNullOrEmpty(err) && result.Plan != null)
                    err = result.Plan.Diagnostics.Count > 0 ? string.Join("; ", result.Plan.Diagnostics) : "Проверка не пройдена";
                result.Error = string.IsNullOrEmpty(err) ? "Установка не выполнена" : err;
            }
            return result;
        }

        public async Task<SingBoxInfo> SingBoxStatusAsync(CancellationToken ct)
        {
            var run = await RunAsync("singbox status --json", "", 60000, ct).ConfigureAwait(false);
            var obj = JsonUtil.ParseObject(run.StdOut);
            if (obj != null)
            {
                if (obj.ContainsKey("installed") && !JsonUtil.GetBool(obj, "installed"))
                {
                    return new SingBoxInfo { Installed = false, Platform = JsonUtil.GetString(obj, "platform") };
                }
                if (obj.ContainsKey("binary_path") || obj.ContainsKey("version"))
                {
                    return ParseSingBox(obj, true);
                }
            }
            return new SingBoxInfo
            {
                Installed = false,
                Error = run.Error ?? Redaction.FirstLine(run.StdErr)
            };
        }

        public async Task<SingBoxInfo> SingBoxInstallAsync(CancellationToken ct)
        {
            var run = await RunAsync("singbox install --json", "", 600000, ct).ConfigureAwait(false);
            var obj = JsonUtil.ParseObject(run.StdOut);
            if (run.ExitCode == 0 && obj != null)
            {
                var info = ParseSingBox(obj, true);
                info.Installed = true;
                return info;
            }
            return new SingBoxInfo
            {
                Installed = false,
                Error = run.Error ?? Redaction.FirstLine(run.StdErr)
            };
        }

        private static SingBoxInfo ParseSingBox(Dictionary<string, object> obj, bool cached)
        {
            return new SingBoxInfo
            {
                Installed = true,
                Platform = JsonUtil.GetString(obj, "platform"),
                Version = JsonUtil.GetString(obj, "version"),
                Dir = JsonUtil.GetString(obj, "dir"),
                BinaryPath = JsonUtil.GetString(obj, "binary_path"),
                LibCronetPath = JsonUtil.GetString(obj, "libcronet_path"),
                Cached = cached || JsonUtil.GetBool(obj, "cached")
            };
        }

        public async Task<IExitSession> StartExitAsync(string startRequestJson, Action<ExitEvent> onEvent, Action<int> onExit, CancellationToken ct)
        {
            if (!File.Exists(CliPath)) throw new FileNotFoundException("openflux-relay.exe не найден", CliPath);
            var p = new Process { StartInfo = NewStartInfo(CliPath, "control"), EnableRaisingEvents = true };
            p.Start();
            var job = JobObject.TryCreateFor(p);
            var session = new CliExitSession(p, job, onEvent, onExit);
            try
            {
                session.WriteStart(startRequestJson);
            }
            catch
            {
                session.Terminate();
                session.Dispose();
                throw;
            }
            await Task.FromResult(0).ConfigureAwait(false);
            return session;
        }
    }
}
