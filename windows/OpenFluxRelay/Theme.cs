using System;
using System.IO;
using System.Reflection;
using System.Windows;
using System.Windows.Markup;

namespace OpenFluxRelay
{
    public static class Theme
    {
        public static ResourceDictionary Load()
        {
            var asm = Assembly.GetExecutingAssembly();
            using (var stream = asm.GetManifestResourceStream("OpenFluxRelay.Theme.xaml"))
            {
                if (stream == null) throw new InvalidOperationException("Theme.xaml resource is missing");
                using (var reader = new StreamReader(stream))
                {
                    return (ResourceDictionary)XamlReader.Load(reader.BaseStream);
                }
            }
        }

        public static Style Style(string key)
        {
            return (Style)Application.Current.FindResource(key);
        }

        public static System.Windows.Media.Brush Brush(string key)
        {
            return (System.Windows.Media.Brush)Application.Current.FindResource(key);
        }
    }
}
