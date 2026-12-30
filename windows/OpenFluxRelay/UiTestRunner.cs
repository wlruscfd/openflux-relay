using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Net;
using System.Net.Sockets;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Automation;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Media.Imaging;
using System.Windows.Threading;

namespace OpenFluxRelay
{
    public class FakeServerBackend : IRelayBackend
    {
        public string CliPath { get { return "fake"; } }
        public int PlanCalls;
        public int ApplyCalls;
        public bool PlanReady = true;
        public bool ApplyOK = true;

        public Task<ClientLinkResult> GetClientLinkAsync(string profileJson, CancellationToken ct)
        {
            return Task.FromResult(new ClientLinkResult { Available = false, Reason = "тестовый адаптер" });
        }

        public async Task<ProvisionRunResult> ProvisionPlanAsync(ServerForm form, CancellationToken ct)
        {
            PlanCalls++;
            await Task.Delay(40, ct);
            var plan = new ProvisionPlan
            {
                Ready = PlanReady,
                Domain = form.Domain,
                ServerAddr = form.Host,
                OS = "Linux",
                Arch = "amd64",
                Existing = true,
                CaddyMode = "existing",
                CaddyVersion = "v2.11.7",
                CaddyConfigPath = "/etc/caddy/Caddyfile",
                CaddyService = "caddy.service",
                CaddyForwardProxy = true,
                CaddyHTTP3 = true,
                SSHHostKey = "SHA256:fake",
                BackupDir = "/var/backups/openflux-relay/20261227T000000Z",
                TemplateID = "04",
                Steps = new List<string> { "strict SSH preflight", "inspect existing Caddy", "backup Caddyfile", "verify HTTPS/HTTP3 and Naive" }
            };
            plan.Checks.Add(new ProvisionCheck { Name = "existing-caddy", OK = true, Detail = "Caddy v2.11.7 listens on shared TCP 443 and UDP 443; isolated vhost mode" });
            plan.Checks.Add(new ProvisionCheck { Name = "forward-proxy", OK = PlanReady, Detail = PlanReady ? "existing Caddy has http.handlers.forward_proxy module" : "existing Caddy lacks http.handlers.forward_proxy" });
            plan.Checks.Add(new ProvisionCheck { Name = "dns", OK = true, Detail = form.Domain + " -> 203.0.113.10" });
            if (!PlanReady)
            {
                plan.Diagnostics.Add("existing Caddy lacks http.handlers.forward_proxy module");
                plan.Conflicts.Add(new ProvisionConflict { Protocol = "tcp", Address = "0.0.0.0:443", Process = "users:((\"nginx\",pid=99))", Detail = "busy" });
            }
            return new ProvisionRunResult { ExitCode = PlanReady ? 0 : 2, Plan = plan, Error = PlanReady ? "" : "existing Caddy lacks http.handlers.forward_proxy module" };
        }

        public async Task<ProvisionRunResult> ProvisionApplyAsync(ServerForm form, CancellationToken ct)
        {
            ApplyCalls++;
            await Task.Delay(40, ct);
            if (!ApplyOK)
            {
                return new ProvisionRunResult
                {
                    ExitCode = 1,
                    Apply = new ProvisionApply { OK = false, Action = "apply", Domain = form.Domain, Message = "apply failed" },
                    Error = "apply failed"
                };
            }
            var apply = new ProvisionApply
            {
                OK = true,
                Action = "apply",
                Domain = form.Domain,
                SiteURL = "https://" + form.Domain,
                BackupDir = "/var/backups/openflux-relay/20261227T000000Z",
                Message = "applied in shared existing-Caddy mode; normal HTTPS/HTTP3 static template and authenticated HTTP/3 Naive forward_proxy on isolated vhost",
                NaiveUri = "quic://ofx:supersecret@example.invalid:443#openflux-relay",
                AccessPath = "/local/state/access.json"
            };
            apply.Checks.Add(new ProvisionCheck { Name = "https", OK = true, Detail = "HTTP/2 200" });
            apply.Checks.Add(new ProvisionCheck { Name = "naive-quic", OK = true, Detail = "HTTP/3 200 authorized, invalid credentials rejected" });
            return new ProvisionRunResult { ExitCode = 0, Apply = apply };
        }

        public Task<SingBoxInfo> SingBoxStatusAsync(CancellationToken ct)
        {
            return Task.FromResult(new SingBoxInfo { Installed = true, Version = "1.14.11", Platform = "windows-amd64", BinaryPath = "fake\\sing-box.exe", LibCronetPath = "fake\\libcronet.dll", Cached = true });
        }

        public Task<SingBoxInfo> SingBoxInstallAsync(CancellationToken ct)
        {
            return Task.FromResult(new SingBoxInfo { Installed = true, Version = "1.14.11", Platform = "windows-amd64" });
        }

        public Task<IExitSession> StartExitAsync(string startRequestJson, Action<ExitEvent> onEvent, Action<int> onExit, CancellationToken ct)
        {
            throw new NotSupportedException("fake backend is only for provisioning UI tests");
        }
    }

    public static class UiTestRunner
    {
        public static int ExitCode = 1;
        private static readonly List<Dictionary<string, object>> Results = new List<Dictionary<string, object>>();
        private static string _outDir;
        private static int _passed;
        private static int _failed;

        public static MainWindow Start(Application app, string outDir)
        {
            _outDir = Path.GetFullPath(outDir);
            Directory.CreateDirectory(_outDir);
            var dataDir = Path.Combine(_outDir, "data-main");
            if (Directory.Exists(dataDir)) Directory.Delete(dataDir, true);
            var backend = new CliRelayBackend();
            var window = new MainWindow(backend, dataDir);
            window.Loaded += async (s, e) =>
            {
                try
                {
                    await RunAllAsync(window, backend, dataDir);
                }
                catch (Exception ex)
                {
                    Check("ui-test.unhandled", false, ex.ToString());
                }
                finally
                {
                    WriteResults();
                    ExitCode = _failed == 0 ? 0 : 1;
                    try { window.CloseInstantForTest(); } catch { }
                    try { app.Shutdown(ExitCode); } catch { }
                }
            };
            return window;
        }

        private static void Check(string name, bool ok, string detail = "")
        {
            if (ok) _passed++; else _failed++;
            Results.Add(new Dictionary<string, object> { { "name", name }, { "ok", ok }, { "detail", detail ?? "" } });
        }

        private static void WriteResults()
        {
            var doc = new Dictionary<string, object>
            {
                { "passed", _passed },
                { "failed", _failed },
                { "tests", Results },
                { "environment", new Dictionary<string, object> {
                    { "os", Environment.OSVersion.ToString() },
                    { "framework", Environment.Version.ToString() },
                    { "clientAreaAnimation", SystemParameters.ClientAreaAnimation },
                    { "machine", Environment.MachineName },
                    { "userInteractive", Environment.UserInteractive }
                } }
            };
            File.WriteAllText(Path.Combine(_outDir, "ui-test-results.json"), JsonUtil.Serialize(doc), new UTF8Encoding(false));
        }

        private static async Task WaitLoaded(Window window)
        {
            if (window.IsLoaded) return;
            var tcs = new TaskCompletionSource<bool>();
            RoutedEventHandler h = null;
            h = (s, e) => { window.Loaded -= h; tcs.TrySetResult(true); };
            window.Loaded += h;
            window.Show();
            await tcs.Task;
            await Task.Delay(120);
        }

        private static async Task<bool> WaitUntil(Func<bool> condition, int timeoutMs, int stepMs = 20)
        {
            var sw = Stopwatch.StartNew();
            while (sw.ElapsedMilliseconds < timeoutMs)
            {
                if (condition()) return true;
                await Task.Delay(stepMs);
            }
            return condition();
        }

        private static int FreePort()
        {
            var l = new TcpListener(IPAddress.Loopback, 0);
            l.Start();
            int port = ((IPEndPoint)l.LocalEndpoint).Port;
            l.Stop();
            return port;
        }

        private static bool HasMotion(MotionSettings m, string name, double duration, string curve)
        {
            return m.Records.Any(r => r.Name == name && Math.Abs(r.DurationMs - duration) < 0.01 && r.Curve == curve && r.Applied);
        }

        private static string MotionSummary(MotionSettings m)
        {
            return string.Join("; ", m.Records.Select(r => r.Name + ":" + r.DurationMs + ":" + r.Curve + ":" + r.Applied).Take(80));
        }

        private static void CaptureRoot(FrameworkElement root, string path)
        {
            root.UpdateLayout();
            int w = (int)Math.Max(1, Math.Round(root.ActualWidth));
            int h = (int)Math.Max(1, Math.Round(root.ActualHeight));
            var rtb = new RenderTargetBitmap(w, h, 96, 96, PixelFormats.Pbgra32);
            rtb.Render(root);
            var enc = new PngBitmapEncoder();
            enc.Frames.Add(BitmapFrame.Create(rtb));
            using (var fs = File.Create(path)) enc.Save(fs);
        }

        private static async Task RunAllAsync(MainWindow window, CliRelayBackend backend, string dataDir)
        {
            var screens = Path.Combine(_outDir, "screens");
            Directory.CreateDirectory(screens);

            // 1. Real window, profile creation through the approved editor.
            await window.SetContentViewportSizeAsync(850, 550);
            Check("window.loaded", window.IsLoaded && window.ContentWidthForTest > 600, "content=" + window.ContentWidthForTest + "x" + window.ContentHeightForTest);
            Check("window.min-values", window.MinWidth >= 650 && window.MinHeight >= 520, "min=" + window.MinWidth + "x" + window.MinHeight);
            Check("window.start-empty", window.ProfileNamesForTest.Count == 0 && window.SelectedNameTextForTest == "Профиль не выбран");

            window.FocusCreateButtonForTest();
            window.OpenProfileEditorForTest();
            Check("motion.form-open-opacity-spec", HasMotion(window.Motion, "form-open-opacity", 120, "EaseOut"), MotionSummary(window.Motion));
            Check("motion.form-open-translate-spec", HasMotion(window.Motion, "form-open-translate", 160, "EaseOut"), MotionSummary(window.Motion));
            await Task.Delay(250);
            bool openSettled = await WaitUntil(() => window.ModalVisibleForTest && window.ActiveModalPanelForTest != null && window.ActiveModalPanelForTest.Visibility == Visibility.Visible && Math.Abs(window.ActiveModalPanelForTest.Opacity - 1) < 0.001 && Math.Abs(window.ActiveModalTranslateForTest.Y) < 0.01, 1500);
            Check("form.open-visible", openSettled,
                "opacity=" + (window.ActiveModalPanelForTest != null ? window.ActiveModalPanelForTest.Opacity : -1) + " y=" + (window.ActiveModalTranslateForTest != null ? window.ActiveModalTranslateForTest.Y : -999));
            bool focusName = await WaitUntil(() => window.FocusedElementAutomationNameForTest == "Имя профиля", 1200);
            Check("form.focus-first-field", focusName, "focused=" + window.FocusedElementAutomationNameForTest);

            // Required fields and dynamic validation.
            window.FillProfileForTest("Дом", "dion", "", false);
            Check("form.validation-url-required", !window.ProfileSaveEnabledForTest);
            window.FillProfileForTest("Дом", "dion", "https://example.invalid/room", false);
            Check("form.validation-url-present", window.ProfileSaveEnabledForTest);
            window.FillOkForTest("OK test", "127.0.0.1:0", "");
            Check("form.validation-ok-key", !window.ProfileSaveEnabledForTest);
            window.FillOkForTest("OK test", "", "localtestkey");
            Check("form.validation-ok-listen", !window.ProfileSaveEnabledForTest);
            window.FillOkForTest("OK test", "127.0.0.1:0", "localtestkey");
            Check("form.validation-ok-complete", window.ProfileSaveEnabledForTest);

            // Save DION profile through UI.
            window.FillProfileForTest("Дом", "dion", "https://example.invalid/room", false);
            window.SaveProfileForTest();
            Check("motion.form-close-spec", HasMotion(window.Motion, "form-close-opacity", 100, "EaseIn") && HasMotion(window.Motion, "form-close-translate", 100, "EaseIn"), MotionSummary(window.Motion));
            bool closeDone = await WaitUntil(() => !window.ModalVisibleForTest && window.ActiveModalPanelForTest == null && window.FocusedElementAutomationNameForTest == "Создать профиль", 1200);
            Check("form.closed-after-save", closeDone && window.ProfileNamesForTest.Count == 1 && window.ProfileNamesForTest[0] == "Дом",
                "closeDone=" + closeDone + " modal=" + window.ModalVisibleForTest + " panel=" + (window.ActiveModalPanelForTest != null) + " focused=" + window.FocusedElementAutomationNameForTest);
            Check("form.focus-returned", window.FocusedElementAutomationNameForTest == "Создать профиль", "focused=" + window.FocusedElementAutomationNameForTest);
            Check("overview.route-reflection", window.RouteRoomValueForTest == "DION" && window.SelectedNameTextForTest == "Дом" && window.RouteEgressValueForTest == "Через этот ПК");

            int localPort = FreePort();
            window.FocusCreateButtonForTest();
            window.OpenProfileEditorForTest();
            await Task.Delay(160);
            window.FillOkForTest("Локальный", "127.0.0.1:" + localPort, "localtestkey");
            window.SaveProfileForTest();
            await Task.Delay(160);
            window.FocusCreateButtonForTest();
            window.OpenProfileEditorForTest();
            await Task.Delay(160);
            window.FillOkForTest("Ошибка", "127.0.0.1:99999", "localtestkey");
            window.SaveProfileForTest();
            await Task.Delay(160);
            Check("profiles.three-created", window.ProfileNamesForTest.SequenceEqual(new[] { "Дом", "Локальный", "Ошибка" }), string.Join(",", window.ProfileNamesForTest));
            var storeFile = Path.Combine(dataDir, "state.bin");
            byte[] storeBytes = File.Exists(storeFile) ? File.ReadAllBytes(storeFile) : new byte[0];
            string storeAsText = Encoding.UTF8.GetString(storeBytes);
            Check("store.encrypted-file", storeBytes.Length > 32 && !storeAsText.Contains("example.invalid") && !storeAsText.Contains("Локальный") && !storeAsText.StartsWith("{"));
            Check("profile.summary-display-clean-log", window.SelectedNameTextForTest == "Ошибка" && !window.LogTextsForTest.Any(t => t.Contains("quic://") || t.Contains("supersecret")));

            // Persist and verify cross-process read after closing window.
            string verifyOut = Path.Combine(_outDir, "store-verify.json");
            window.CloseInstantForTest();
            await Task.Delay(150);
            var lastError = window.LogTextsForTest.LastOrDefault(t => t.StartsWith("ERROR:", StringComparison.Ordinal));
            Check("window.closed-cleanly", !window.HasActiveForTest);
            var psi = new ProcessStartInfo(Process.GetCurrentProcess().MainModule.FileName,
                "--verify-store \"" + dataDir + "\" \"" + verifyOut + "\"")
            {
                UseShellExecute = false, CreateNoWindow = true
            };
            using (var vp = Process.Start(psi))
            {
                bool ended = vp.WaitForExit(10000);
                Check("store.restart-second-process-exit", ended && vp.ExitCode == 0, "exit=" + (ended ? vp.ExitCode.ToString() : "timeout"));
            }
            var summaryObj = JsonUtil.ParseObject(File.Exists(verifyOut) ? File.ReadAllText(verifyOut) : "");
            var namesAfterRestart = JsonUtil.GetObjectList(summaryObj, "profiles").Select(p => JsonUtil.GetString(p, "name")).ToList();
            Check("store.restart-reads-profiles", namesAfterRestart.SequenceEqual(new[] { "Дом", "Локальный", "Ошибка" }), string.Join(",", namesAfterRestart) + " raw=" + (summaryObj == null ? "null" : "ok"));

            var window2 = new MainWindow(new CliRelayBackend(), dataDir);
            await WaitLoaded(window2);
            Check("window2.restored-ui", window2.ProfileNamesForTest.SequenceEqual(new[] { "Дом", "Локальный", "Ошибка" }) && window2.SelectedNameTextForTest == "Ошибка", "selected=" + window2.SelectedNameTextForTest);

            // Selection marker animation and immediate details update.
            var dom = window2.StoreForTest.Data.Profiles.First(p => p.Name == "Дом");
            var local = window2.StoreForTest.Data.Profiles.First(p => p.Name == "Локальный");
            var bad = window2.StoreForTest.Data.Profiles.First(p => p.Name == "Ошибка");
            int selBefore = window2.Motion.Records.Count;
            window2.SelectForTest(local.Id);
            bool immediateName = window2.SelectedNameTextForTest == "Локальный";
            bool selectionAnim = window2.Motion.Records.Skip(selBefore).Any(r => r.Name == "selection-marker" && Math.Abs(r.DurationMs - 180) < 0.01 && r.Curve == "EaseInOut" && r.Applied);
            await Task.Delay(240);
            double expectedY = 1 * 44 + 8;
            Check("motion.selection-marker", immediateName && selectionAnim && Math.Abs(window2.SelectionMarkerYForTest - expectedY) < 0.5,
                "immediate=" + immediateName + " anim=" + selectionAnim + " y=" + window2.SelectionMarkerYForTest + " expected=" + expectedY + " rec=" + MotionSummary(window2.Motion));

            // Client link availability and copy confirmation.
            window2.SelectForTest(dom.Id);
            bool copyAvailable = await WaitUntil(() => window2.CopyButtonEnabledForTest, 5000);
            Check("clientlink.available-for-simple-dion", copyAvailable, "tooltip=" + window2.CopyTooltipForTest);
            window2.ClickCopyForTest();
            bool copiedVisible = await WaitUntil(() => window2.CopyConfirmVisibilityForTest == Visibility.Visible && window2.CopyConfirmOpacityForTest > 0.9, 500);
            string clip = "";
            try { clip = Clipboard.ContainsText() ? Clipboard.GetText() : ""; } catch { }
            var decodedClip = DecodeAndroidImportLink(clip);
            bool clipFormatOk = copiedVisible && decodedClip != null &&
                JsonUtil.GetString(decodedClip, "name") == "Дом" &&
                JsonUtil.GetString(decodedClip, "mode") == "manual" &&
                JsonUtil.GetString(decodedClip, "transport") == "dion" &&
                JsonUtil.GetString(decodedClip, "doc_url") == "https://example.invalid/room" &&
                JsonUtil.GetString(decodedClip, "control_url") == "" &&
                JsonUtil.GetString(decodedClip, "key_token") == "" &&
                !decodedClip.ContainsKey("max_token") && !decodedClip.ContainsKey("max_uid") &&
                JsonUtil.GetInt(decodedClip, "mtu", 0) == 1400 &&
                JsonUtil.GetString(decodedClip, "dns_upstream") == "77.88.8.8" &&
                JsonUtil.GetBool(decodedClip, "auto_reconnect") &&
                !decodedClip.ContainsKey("naive_link") && !decodedClip.ContainsKey("doc_urls") &&
                !decodedClip.ContainsKey("e2e_encryption") && !decodedClip.ContainsKey("client_tokens");
            Check("clientlink.clipboard-write-android-contract", clipFormatOk,
                "visible=" + copiedVisible + " prefix=" + (clip.Length > 24 ? clip.Substring(0, 24) : clip) + " decoded=" + (decodedClip == null ? "null" : clip));
            bool clipNoSecret = clip.StartsWith("openflux://import?data=") && !clip.StartsWith("openflux://v1/") &&
                !clip.Contains("supersecret") && !clip.Contains("quic://") && !clip.Contains("password") && !clip.Contains("ssh");
            if (decodedClip != null)
            {
                var rawClip = Encoding.UTF8.GetString(DecodeBase64Url(ExtractAndroidImportData(clip)));
                clipNoSecret = clipNoSecret && !rawClip.Contains("supersecret") && !rawClip.Contains("quic://") && !rawClip.Contains("naive") && !rawClip.Contains("session") && !rawClip.Contains("tokens");
            }
            Check("clientlink.copy-no-secrets-or-legacy", clipNoSecret, "prefix=" + (clip.Length > 24 ? clip.Substring(0, 24) : clip));
            Check("motion.copy-in-spec", HasMotion(window2.Motion, "copy-confirm-in", 80, "EaseOut"), MotionSummary(window2.Motion));
            await Task.Delay(350);
            Check("copy.visible-after-300ms", window2.CopyConfirmVisibilityForTest == Visibility.Visible && window2.CopyConfirmOpacityForTest > 0.9);
            int copyInBefore = window2.Motion.Records.Count(r => r.Name == "copy-confirm-in");
            window2.ClickCopyForTest();
            bool noFlicker = await WaitUntil(() => window2.CopyConfirmVisibilityForTest == Visibility.Visible && window2.CopyConfirmOpacityForTest > 0.99, 100);
            int copyInAfter = window2.Motion.Records.Count(r => r.Name == "copy-confirm-in");
            Check("copy.repeat-restarts-without-flicker", noFlicker && copyInAfter == copyInBefore, "inBefore=" + copyInBefore + " inAfter=" + copyInAfter + " opacity=" + window2.CopyConfirmOpacityForTest);
            await Task.Delay(470);
            Check("copy.still-visible-inside-hold", window2.CopyConfirmVisibilityForTest == Visibility.Visible && window2.CopyConfirmOpacityForTest > 0.9);
            bool hiddenAfterHold = await WaitUntil(() => window2.CopyConfirmVisibilityForTest != Visibility.Visible || window2.CopyConfirmOpacityForTest < 0.05, 1200);
            Check("copy.hidden-after-hold", hiddenAfterHold, "vis=" + window2.CopyConfirmVisibilityForTest + " opacity=" + window2.CopyConfirmOpacityForTest);
            var copyOut = window2.Motion.Records.LastOrDefault(r => r.Name == "copy-confirm-out");
            Check("motion.copy-out-spec", copyOut != null && Math.Abs(copyOut.DurationMs - 120) < 0.01 && copyOut.Curve == "Linear", copyOut == null ? "none" : copyOut.DurationMs + ":" + copyOut.Curve);

            // Local OK listener profile start -> ready -> stop with real core/CLI.
            window2.SelectForTest(local.Id);
            await Task.Delay(100);
            Check("clientlink.unavailable-for-ok", !window2.CopyButtonEnabledForTest && !string.IsNullOrWhiteSpace(window2.CopyTooltipForTest), "tooltip=" + window2.CopyTooltipForTest);
            int routeStartRec = window2.Motion.Records.Count;
            window2.StartForTest();
            bool running = await WaitUntil(() => window2.StatusTextForTest == "Работает" && window2.HasActiveForTest, 8000);
            Check("exit.start-ready-confirmed", running && window2.ActiveProcessIdForTest > 0, "status=" + window2.StatusTextForTest + " pid=" + window2.ActiveProcessIdForTest);
            bool routeStartRecs = await WaitUntil(() => window2.Motion.Records.Skip(routeStartRec).Any(r => r.Name == "route-marker" && Math.Abs(r.DurationMs - 160) < 0.01 && r.Curve == "EaseOut" && r.Applied) &&
                window2.Motion.Records.Skip(routeStartRec).Any(r => r.Name == "route-line" && Math.Abs(r.DurationMs - 260) < 0.01 && r.Curve == "EaseOut" && r.Applied), 1000);
            await Task.Delay(450);
            Check("motion.route-start", routeStartRecs && window2.RouteProgressForTest > 0.98 && window2.ExitMarkerOpacityForTest > 0.98,
                "progress=" + window2.RouteProgressForTest + " marker=" + window2.ExitMarkerOpacityForTest + " rec=" + MotionSummary(window2.Motion));
            Check("log.ready-event", window2.LogTextsForTest.Any(t => t.Contains("готовность подтверждена")), string.Join(" | ", window2.LogTextsForTest.Skip(Math.Max(0, window2.LogTextsForTest.Count - 8))));

            // Capture running screenshot at 850x550 before stopping.
            await window2.SetContentViewportSizeAsync(850, 550);
            CaptureRoot((FrameworkElement)window2.Content, Path.Combine(screens, "window-running-850x550.png"));

            int activePid = window2.ActiveProcessIdForTest;
            window2.StopForTest();
            bool stopped = await WaitUntil(() => window2.StatusTextForTest == "Остановлено" && !window2.HasActiveForTest, 8000);
            Check("exit.stop-clean", stopped && window2.ActiveHasExitedForTest);
            WaitProcessGone(activePid);
            Check("exit.stop-process-gone", !ProcessExists(activePid), "pid=" + activePid);
            await Task.Delay(450);
            Check("motion.route-stop", window2.RouteProgressForTest < 0.02 && window2.ExitMarkerOpacityForTest < 0.93,
                "progress=" + window2.RouteProgressForTest + " marker=" + window2.ExitMarkerOpacityForTest + " rec=" + MotionSummary(window2.Motion));
            Check("log.stop-event", window2.LogTextsForTest.Any(t => t.Contains("остановлен")));

            // Error handling (invalid listen address) with real CLI.
            window2.SelectForTest(bad.Id);
            await Task.Delay(100);
            window2.StartForTest();
            bool errorState = await WaitUntil(() => window2.StatusTextForTest == "Ошибка" && !window2.HasActiveForTest, 8000);
            Check("exit.error-state", errorState, "status=" + window2.StatusTextForTest + " logs=" + string.Join(" | ", window2.LogTextsForTest.Skip(Math.Max(0, window2.LogTextsForTest.Count - 6))));
            Check("log.error-event", window2.LogTextsForTest.Any(t => t.StartsWith("ERROR:", StringComparison.Ordinal)));
            await Task.Delay(300);
            Check("exit.error-route-calm", window2.RouteProgressForTest < 0.02 && window2.ExitMarkerOpacityForTest < 0.93);

            // Unexpected process death while running.
            window2.SelectForTest(local.Id);
            await Task.Delay(100);
            window2.StartForTest();
            bool running2 = await WaitUntil(() => window2.StatusTextForTest == "Работает" && window2.HasActiveForTest, 8000);
            int crashPid = window2.ActiveProcessIdForTest;
            window2.KillActiveForTest();
            bool crashHandled = await WaitUntil(() => !window2.HasActiveForTest && window2.StatusTextForTest == "Ошибка", 6000);
            WaitProcessGone(crashPid);
            Check("exit.unexpected-exit-handled", running2 && crashHandled && !ProcessExists(crashPid), "running=" + running2 + " handled=" + crashHandled + " status=" + window2.StatusTextForTest + " pid=" + crashPid);
            await Task.Delay(350);

            // Switch profile while running must stop previous process.
            window2.SelectForTest(local.Id);
            await Task.Delay(100);
            window2.StartForTest();
            bool running3 = await WaitUntil(() => window2.StatusTextForTest == "Работает" && window2.HasActiveForTest, 8000);
            int switchPid = window2.ActiveProcessIdForTest;
            window2.SelectForTest(dom.Id);
            bool switchedImmediate = window2.SelectedNameTextForTest == "Дом" && window2.SelectedIdForTest == dom.Id;
            bool oldStopped = await WaitUntil(() => !window2.HasActiveForTest, 8000);
            WaitProcessGone(switchPid);
            Check("switch.stops-previous-process", running3 && switchedImmediate && oldStopped && !ProcessExists(switchPid),
                "running=" + running3 + " immediate=" + switchedImmediate + " stopped=" + oldStopped + " pid=" + switchPid + " status=" + window2.StatusTextForTest);
            await Task.Delay(350);

            // Sizes 650x520 and 850x550 + screenshots + layout bounds.
            await window2.SetContentViewportSizeAsync(650, 520);
            bool size650 = Math.Abs(window2.ContentWidthForTest - 650) <= 1.5 && Math.Abs(window2.ContentHeightForTest - 520) <= 1.5;
            var overflow650 = window2.LayoutOverflowIssuesForTest();
            Check("layout.size-650x520", size650 && overflow650.Count == 0, "actual=" + window2.ContentWidthForTest + "x" + window2.ContentHeightForTest + " overflow=" + string.Join("; ", overflow650));
            CaptureRoot((FrameworkElement)window2.Content, Path.Combine(screens, "window-650x520.png"));
            await window2.SetContentViewportSizeAsync(850, 550);
            bool size850 = Math.Abs(window2.ContentWidthForTest - 850) <= 1.5 && Math.Abs(window2.ContentHeightForTest - 550) <= 1.5;
            var overflow850 = window2.LayoutOverflowIssuesForTest();
            Check("layout.size-850x550", size850 && overflow850.Count == 0, "actual=" + window2.ContentWidthForTest + "x" + window2.ContentHeightForTest + " overflow=" + string.Join("; ", overflow850));
            CaptureRoot((FrameworkElement)window2.Content, Path.Combine(screens, "window-850x550.png"));

            // Keyboard navigation, modal focus trap and Escape close.
            await window2.SetContentViewportSizeAsync(650, 520);
            await Task.Delay(100);
            window2.FocusCreateButtonForTest();
            window2.OpenProfileEditorForTest();
            await Task.Delay(220);
            var visited = new List<string>();
            bool stayedInside = true;
            for (int i = 0; i < 26; i++)
            {
                var focused = window2.FocusedElementForTest;
                if (focused == null) { stayedInside = false; break; }
                visited.Add(window2.FocusedElementAutomationNameForTest);
                if (!window2.IsFocusedInsideModalForTest) { stayedInside = false; break; }
                var moved = focused.MoveFocus(new TraversalRequest(FocusNavigationDirection.Next));
                if (!moved) break;
                await Task.Delay(15);
            }
            Check("keyboard.modal-tab-cycle", stayedInside && visited.Distinct().Count() >= 6, "count=" + visited.Distinct().Count() + " visited=" + string.Join("|", visited.Distinct()));
            CaptureRoot((FrameworkElement)window2.Content, Path.Combine(screens, "modal-profile-650x520.png"));
            var keySrc = PresentationSource.FromVisual(window2);
            var escArgs = new KeyEventArgs(Keyboard.PrimaryDevice, keySrc, 0, Key.Escape) { RoutedEvent = Keyboard.PreviewKeyDownEvent };
            window2.RaiseEvent(escArgs);
            bool escClosed = await WaitUntil(() => !window2.ModalVisibleForTest && window2.ActiveModalPanelForTest == null && window2.FocusedElementAutomationNameForTest == "Создать профиль", 1200);
            Check("keyboard.escape-closes-modal", escClosed,
                "modal=" + window2.ModalVisibleForTest + " focus=" + window2.FocusedElementAutomationNameForTest + " panel=" + (window2.ActiveModalPanelForTest != null));

            // Accessibility names on overview and visible controls.
            await Task.Delay(100);
            string a11y = window2.AccessibilityIssuesForTest();
            Check("accessibility.names", string.IsNullOrEmpty(a11y), a11y);

            // Reduced motion: instant spatial transitions, text/status immediately.
            window2.Motion.AnimationsEnabled = false;
            int appliedBefore = window2.Motion.Records.Count(r => r.Applied);
            window2.FocusCreateButtonForTest();
            window2.OpenProfileEditorForTest();
            bool rmOpen = window2.ModalVisibleForTest && window2.ActiveModalPanelForTest.Visibility == Visibility.Visible &&
                Math.Abs(window2.ActiveModalPanelForTest.Opacity - 1) < 0.01 && Math.Abs(window2.ActiveModalTranslateForTest.Y) < 0.01;
            window2.CloseModalForTest();
            bool rmClose = !window2.ModalVisibleForTest && window2.ActiveModalPanelForTest == null && window2.FocusedElementAutomationNameForTest == "Создать профиль";
            int appliedAfter = window2.Motion.Records.Count(r => r.Applied);
            Check("reduced-motion.modal-instant", rmOpen && rmClose && appliedAfter == appliedBefore, "open=" + rmOpen + " close=" + rmClose + " appliedBefore=" + appliedBefore + " after=" + appliedAfter);

            window2.SelectForTest(local.Id);
            await Task.Delay(80);
            window2.StartForTest();
            bool rmRunning = await WaitUntil(() => window2.StatusTextForTest == "Работает" && window2.HasActiveForTest, 8000);
            bool rmRouteOn = window2.RouteProgressForTest > 0.98 && window2.ExitMarkerOpacityForTest > 0.98;
            int appliedRoute = window2.Motion.Records.Count(r => r.Applied);
            window2.StopForTest();
            bool rmStopped = await WaitUntil(() => window2.StatusTextForTest == "Остановлено" && !window2.HasActiveForTest, 8000);
            bool rmRouteOff = window2.RouteProgressForTest < 0.02 && window2.ExitMarkerOpacityForTest < 0.93;
            Check("reduced-motion.route-instant", rmRunning && rmStopped && rmRouteOn && rmRouteOff &&
                window2.Motion.Records.Count(r => r.Applied) == appliedRoute,
                "running=" + rmRunning + " stopped=" + rmStopped + " on=" + rmRouteOn + " off=" + rmRouteOff);

            // Reduced motion selection marker jumps immediately as well.
            window2.SelectForTest(dom.Id);
            bool rmSelection = Math.Abs(window2.SelectionMarkerYForTest - 8) < 0.01;
            Check("reduced-motion.selection-instant", rmSelection && window2.SelectedNameTextForTest == "Дом", "y=" + window2.SelectionMarkerYForTest + " name=" + window2.SelectedNameTextForTest);

            // Reduced motion copy confirmation keeps text timing (appears, stays ~1s, disappears).
            window2.SelectForTest(dom.Id);
            await WaitUntil(() => window2.CopyButtonEnabledForTest, 5000);
            window2.ClickCopyForTest();
            bool rmCopyIn = window2.CopyConfirmVisibilityForTest == Visibility.Visible && window2.CopyConfirmOpacityForTest > 0.99;
            await Task.Delay(500);
            bool rmCopyHold = window2.CopyConfirmVisibilityForTest == Visibility.Visible && window2.CopyConfirmOpacityForTest > 0.99;
            bool rmCopyOut = await WaitUntil(() => window2.CopyConfirmVisibilityForTest != Visibility.Visible || window2.CopyConfirmOpacityForTest < 0.05, 1200);
            Check("reduced-motion.copy-confirm", rmCopyIn && rmCopyHold && rmCopyOut, "in=" + rmCopyIn + " hold=" + rmCopyHold + " out=" + rmCopyOut);

            // Sing-box status via real CLI (no download triggered).
            window2.Motion.AnimationsEnabled = true;
            window2.OpenSingBoxForTest();
            bool sbStatus = await WaitUntil(() => window2.SingBoxStatusTextForTest != "Проверка…" && window2.SingBoxStatusTextForTest.Contains("sing-box"), 6000);
            Check("singbox.status-modal", sbStatus && window2.SingBoxInstallEnabledForTest,
                "status=" + window2.SingBoxStatusTextForTest + " result=" + window2.SingBoxResultTextForTest + " installEnabled=" + window2.SingBoxInstallEnabledForTest);
            if (sbStatus && window2.SingBoxInstallEnabledForTest)
            {
                await window2.RunSingBoxInstallForTest();
                bool sbInstallDone = await WaitUntil(() => !window2.SingBoxBusyForTest && window2.SingBoxResultTextForTest.Contains("загружен и проверен"), 15000);
                Check("singbox.install-action-cli", sbInstallDone && window2.SingBoxStatusTextForTest.Contains("загружен"),
                    "status=" + window2.SingBoxStatusTextForTest + " result=" + window2.SingBoxResultTextForTest);
            }
            window2.CloseModalForTest();
            await Task.Delay(160);

            // Journal modal reflects real events and contains no secrets.
            window2.OpenJournalForTest();
            await Task.Delay(160);
            string journalText = window2.JournalTextForTest;
            Check("journal.contains-events", journalText.Contains("готовность подтверждена") && journalText.Contains("остановлен"));
            Check("journal.no-secrets", !journalText.Contains("quic://") && !journalText.Contains("supersecret") && !journalText.Contains("key_token\""));
            window2.CloseModalForTest();
            await Task.Delay(160);
            window2.CloseInstantForTest();
            await Task.Delay(100);

            // Real provision CLI process wiring, safely pointed at loopback port 1 with a temp known_hosts.
            try
            {
                string kh = Path.Combine(_outDir, "known_hosts-test");
                File.WriteAllText(kh, "");
                var cliBackend = new CliRelayBackend(null, kh);
                var safeRes = await cliBackend.ProvisionPlanAsync(new ServerForm { Host = "127.0.0.1", Port = "1", User = "root", Domain = "relay.test" }, CancellationToken.None);
                Check("server.cli-process-wiring-safe-local", safeRes != null && !string.IsNullOrWhiteSpace(safeRes.Error),
                    safeRes == null ? "null" : ("exit=" + safeRes.ExitCode + " error=" + safeRes.Error));
            }
            catch (Exception ex)
            {
                Check("server.cli-process-wiring-safe-local", false, ex.Message);
            }

            // 2. Server setup form with test adapter over the same backend interface.
            var fake = new FakeServerBackend();
            var dataDir2 = Path.Combine(_outDir, "data-server");
            if (Directory.Exists(dataDir2)) Directory.Delete(dataDir2, true);
            var window3 = new MainWindow(fake, dataDir2);
            await WaitLoaded(window3);
            await window3.SetContentViewportSizeAsync(650, 520);
            window3.OpenServerSetupForTest();
            await Task.Delay(160);
            window3.SetServerFormForTest("203.0.113.10", "22", "root", "relay.test", "");
            await window3.RunServerCheckForTest();
            await Task.Delay(180);
            Check("server.plan-shows-and-enables-install", fake.PlanCalls == 1 && window3.ServerPlanVisibleForTest && window3.ServerInstallEnabledForTest &&
                window3.ServerResultStatusTextForTest.Contains("пройдена") && fake.ApplyCalls == 0,
                "planCalls=" + fake.PlanCalls + " install=" + window3.ServerInstallEnabledForTest + " status=" + window3.ServerResultStatusTextForTest);
            string planText = window3.ServerPlanContentTextForTest;
            Check("server.plan-existing-caddy-visible", planText.Contains("existing") && planText.Contains("forward_proxy: да") && planText.Contains("HTTP/3: да") && planText.Contains("existing-caddy"), planText);
            Check("motion.check-result-spec", HasMotion(window3.Motion, "check-result-opacity", 120, "EaseOut") && HasMotion(window3.Motion, "check-result-scale", 120, "EaseOut"), MotionSummary(window3.Motion));
            CaptureRoot((FrameworkElement)window3.Content, Path.Combine(screens, "modal-server-plan-650x520.png"));

            window3.SetServerFormForTest("203.0.113.10", "22", "root", "changed.test", "");
            Check("server.edit-invalidates-plan", !window3.ServerInstallEnabledForTest && window3.ServerResultStatusTextForTest.Contains("изменены") && fake.ApplyCalls == 0,
                "install=" + window3.ServerInstallEnabledForTest + " status=" + window3.ServerResultStatusTextForTest);

            window3.SetServerFormForTest("203.0.113.10", "22", "root", "relay.test", "");
            await window3.RunServerCheckForTest();
            await Task.Delay(80);
            Check("server.recheck-enables", fake.PlanCalls == 2 && window3.ServerInstallEnabledForTest);
            await window3.RunServerInstallForTest();
            await Task.Delay(180);
            var savedServer = window3.StoreForTest.Data.Servers.FirstOrDefault(s => s.Domain == "relay.test");
            Check("server.apply-explicit-and-saved", fake.ApplyCalls == 1 && savedServer != null && savedServer.NaiveUri.StartsWith("quic://") &&
                window3.ServerResultStatusTextForTest.Contains("Сервер настроен") && !window3.ServerInstallEnabledForTest,
                "applyCalls=" + fake.ApplyCalls + " status=" + window3.ServerResultStatusTextForTest + " server=" + (savedServer != null));
            Check("server.result-visible", window3.ServerPlanContentTextForTest.Contains("shared existing-Caddy") && window3.ServerPlanContentTextForTest.Contains("https://relay.test"), window3.ServerPlanContentTextForTest);
            Check("server.logs-no-secret", !window3.LogTextsForTest.Any(t => t.Contains("supersecret") || t.Contains("quic://")), string.Join(" | ", window3.LogTextsForTest));

            // Create a Naive-egress profile through UI using the saved server.
            window3.CloseModalForTest();
            await Task.Delay(160);
            window3.OpenProfileEditorForTest();
            await Task.Delay(160);
            window3.FillProfileForTest("Через сервер", "dion", "https://example.invalid/room2", true, savedServer.Id);
            Check("profile.naive-egress-form-valid", window3.ProfileSaveEnabledForTest);
            window3.SaveProfileForTest();
            bool naiveSaved = await WaitUntil(() => window3.StoreForTest.Data.Profiles.Any(p => p.Name == "Через сервер" && p.Egress == "naive" && p.ServerId == savedServer.Id), 1200);
            var naiveProf = window3.StoreForTest.Data.Profiles.FirstOrDefault(p => p.Name == "Через сервер");
            string fullJson = naiveProf != null ? TransportCatalog.BuildGoProfileJson(naiveProf, savedServer, true) : "";
            string clientSafeJson = naiveProf != null ? TransportCatalog.BuildGoProfileJson(naiveProf, savedServer, false) : "";
            Check("profile.naive-egress-saved-and-displayed", naiveSaved && window3.SelectedNameTextForTest == "Через сервер" &&
                window3.RouteEgressValueForTest == "Свой сервер · Naive+QUIC" && fullJson.Contains("naive_link") && fullJson.Contains("quic://") && !clientSafeJson.Contains("naive_link"),
                "saved=" + naiveSaved + " selected=" + window3.SelectedNameTextForTest + " egress=" + window3.RouteEgressValueForTest);
            await Task.Delay(120);
            Check("profile.naive-secret-not-logged", !window3.LogTextsForTest.Any(t => t.Contains("supersecret") || t.Contains("quic://")));
            Check("naive-port.explicit-443", window3.EgressDetailTextForTest == "relay.test · UDP 443" &&
                !window3.EgressDetailTextForTest.Contains("supersecret") && !window3.EgressDetailTextForTest.Contains("quic://"),
                "detail=" + window3.EgressDetailTextForTest);

            // Non-standard port 9443 is read from the saved server URI, never exposing URI/password.
            var server9443 = window3.StoreForTest.AddOrUpdateServer("relay-alt.test", "203.0.113.10",
                "quic://ofx:supersecret9443@relay-alt.test:9443#openflux-relay", "https://relay-alt.test", "clean");
            window3.OpenProfileEditorForTest();
            await Task.Delay(160);
            window3.FillProfileForTest("Через сервер 9443", "dion", "https://example.invalid/room3", true, server9443.Id);
            window3.SaveProfileForTest();
            bool saved9443 = await WaitUntil(() => window3.StoreForTest.Data.Profiles.Any(p => p.Name == "Через сервер 9443" && p.ServerId == server9443.Id), 1200);
            Check("naive-port.9443", saved9443 && window3.SelectedNameTextForTest == "Через сервер 9443" &&
                window3.EgressDetailTextForTest == "relay-alt.test · UDP 9443" &&
                !window3.EgressDetailTextForTest.Contains("supersecret9443") && !window3.EgressDetailTextForTest.Contains("quic://"),
                "saved=" + saved9443 + " detail=" + window3.EgressDetailTextForTest);

            // URI without an explicit port falls back to 443.
            var serverDefault = window3.StoreForTest.AddOrUpdateServer("relay-default.test", "203.0.113.10",
                "quic://ofx:supersecretdefault@relay-default.test#openflux-relay", "https://relay-default.test", "clean");
            window3.OpenProfileEditorForTest();
            await Task.Delay(160);
            window3.FillProfileForTest("Через сервер 443", "dion", "https://example.invalid/room4", true, serverDefault.Id);
            window3.SaveProfileForTest();
            bool savedDefault = await WaitUntil(() => window3.StoreForTest.Data.Profiles.Any(p => p.Name == "Через сервер 443" && p.ServerId == serverDefault.Id), 1200);
            Check("naive-port.default-443", savedDefault && window3.SelectedNameTextForTest == "Через сервер 443" &&
                window3.EgressDetailTextForTest == "relay-default.test · UDP 443" &&
                !window3.EgressDetailTextForTest.Contains("supersecretdefault") && !window3.EgressDetailTextForTest.Contains("quic://"),
                "saved=" + savedDefault + " detail=" + window3.EgressDetailTextForTest);
            Check("naive-port.no-uri-or-secret-in-logs", !window3.LogTextsForTest.Any(t => t.Contains("supersecret9443") || t.Contains("supersecretdefault") || t.Contains("quic://")));

            window3.OpenServerSetupForTest();
            await Task.Delay(160);
            fake.PlanReady = false;
            window3.SetServerFormForTest("203.0.113.10", "22", "root", "busy.test", "");
            await window3.RunServerCheckForTest();
            await Task.Delay(180);
            Check("server.plan-not-ready-disables-install", fake.PlanCalls == 3 && !window3.ServerInstallEnabledForTest &&
                window3.ServerResultStatusTextForTest.Contains("проблемы") && window3.ServerPlanContentTextForTest.Contains("Конфликт") && window3.ServerPlanContentTextForTest.Contains("forward_proxy"),
                "status=" + window3.ServerResultStatusTextForTest + " text=" + window3.ServerPlanContentTextForTest);
            bool secretSafe = !window3.LogTextsForTest.Any(t => t.Contains("supersecret") || t.Contains("quic://"));
            window3.CloseModalForTest();
            await Task.Delay(160);
            window3.CloseInstantForTest();
            await Task.Delay(100);
            Check("server.secret-not-logged-final", secretSafe);
        }

        private static string ExtractAndroidImportData(string link)
        {
            const string prefix = "openflux://import?data=";
            if (string.IsNullOrEmpty(link) || !link.StartsWith(prefix, StringComparison.Ordinal)) return "";
            var data = link.Substring(prefix.Length);
            int amp = data.IndexOf('&');
            if (amp >= 0) data = data.Substring(0, amp);
            return data;
        }

        private static byte[] DecodeBase64Url(string data)
        {
            if (string.IsNullOrEmpty(data) || data.IndexOfAny(new[] { '+', '/', '=' }) >= 0) return new byte[0];
            var s = data.Replace('-', '+').Replace('_', '/');
            switch (s.Length % 4)
            {
                case 2: s += "=="; break;
                case 3: s += "="; break;
                case 1: return new byte[0];
            }
            try { return Convert.FromBase64String(s); } catch { return new byte[0]; }
        }

        private static Dictionary<string, object> DecodeAndroidImportLink(string link)
        {
            if (string.IsNullOrEmpty(link) || !link.StartsWith("openflux://import?data=", StringComparison.Ordinal)) return null;
            if (link.IndexOf('&') >= 0) return null;
            var bytes = DecodeBase64Url(ExtractAndroidImportData(link));
            if (bytes.Length == 0) return null;
            return JsonUtil.ParseObject(Encoding.UTF8.GetString(bytes));
        }
        private static void WaitProcessGone(int pid)
        {
            try
            {
                var sw = Stopwatch.StartNew();
                while (sw.ElapsedMilliseconds < 3000)
                {
                    if (!ProcessExists(pid)) return;
                    Thread.Sleep(20);
                }
            }
            catch { }
        }

        private static bool ProcessExists(int pid)
        {
            if (pid <= 0) return false;
            try
            {
                using (var p = Process.GetProcessById(pid))
                {
                    return !p.HasExited;
                }
            }
            catch { return false; }
        }
    }

    internal static class WindowTestExtensions
    {
        public static async Task SetContentViewportSizeAsync(this MainWindow window, double w, double h)
        {
            window.SetContentViewportSize(w, h);
            await Task.Delay(120);
        }
    }
}
