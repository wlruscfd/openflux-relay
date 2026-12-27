using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Text;
using System.Windows;

namespace OpenFluxRelay
{
    public static class Program
    {
        [STAThread]
        public static int Main(string[] args)
        {
            if (args.Length >= 3 && args[0] == "--verify-store")
            {
                return VerifyStore(args[1], args[2]);
            }
            var app = new Application();
            app.Resources.MergedDictionaries.Add(Theme.Load());
            if (args.Length >= 2 && args[0] == "--ui-test")
            {
                app.ShutdownMode = ShutdownMode.OnExplicitShutdown;
                MainWindow testWindow = null;
                try
                {
                    testWindow = UiTestRunner.Start(app, args[1]);
                    app.MainWindow = testWindow;
                    app.Run(testWindow);
                }
                catch (Exception ex)
                {
                    try
                    {
                        var dir = args.Length >= 2 ? args[1] : ".";
                        Directory.CreateDirectory(dir);
                        File.WriteAllText(Path.Combine(dir, "ui-test-crash.txt"), ex.ToString(), Encoding.UTF8);
                    }
                    catch { }
                    return 2;
                }
                return UiTestRunner.ExitCode;
            }
            var window = new MainWindow();
            app.MainWindow = window;
            app.Run(window);
            return 0;
        }

        private static int VerifyStore(string dataDir, string outFile)
        {
            try
            {
                var store = new ProfileStore(dataDir);
                var summary = new Dictionary<string, object>
                {
                    { "profiles", store.Data.Profiles.Select(p => new Dictionary<string, object> { { "name", p.Name }, { "transport", p.Transport }, { "egress", p.Egress } }).ToList() },
                    { "servers", store.Data.Servers.Select(s => s.Domain).ToList() },
                    { "selected", store.SelectedProfile != null ? store.SelectedProfile.Name : "" }
                };
                File.WriteAllText(outFile, JsonUtil.Serialize(summary), new UTF8Encoding(false));
                return 0;
            }
            catch (Exception ex)
            {
                try { File.WriteAllText(outFile, "{\"error\":" + JsonUtil.Serialize(Redaction.Clean(ex.Message)) + "}", new UTF8Encoding(false)); } catch { }
                return 1;
            }
        }
    }
}
