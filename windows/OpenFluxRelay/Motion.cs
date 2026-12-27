using System;
using System.Collections.Generic;
using System.Windows;
using System.Windows.Media;
using System.Windows.Media.Animation;

namespace OpenFluxRelay
{
    public enum MotionCurve
    {
        EaseOut,
        EaseIn,
        EaseInOut,
        Linear
    }

    public class MotionRecord
    {
        public string Name { get; set; }
        public string Property { get; set; }
        public double DurationMs { get; set; }
        public string Curve { get; set; }
        public double From { get; set; }
        public double To { get; set; }
        public bool Applied { get; set; }
    }

    public class MotionSettings
    {
        public bool AnimationsEnabled { get; set; }
        public List<MotionRecord> Records { get; private set; }

        public MotionSettings()
        {
            AnimationsEnabled = SystemParameters.ClientAreaAnimation;
            Records = new List<MotionRecord>();
        }

        public void Record(string name, string property, double durationMs, MotionCurve curve, double from, double to, bool applied)
        {
            Records.Add(new MotionRecord
            {
                Name = name,
                Property = property,
                DurationMs = durationMs,
                Curve = curve.ToString(),
                From = from,
                To = to,
                Applied = applied
            });
        }

        public void UpdateSystemPreference()
        {
            AnimationsEnabled = SystemParameters.ClientAreaAnimation;
        }
    }

    public static class MotionSpec
    {
        public const double FormOpenOpacityMs = 120;
        public const double FormOpenTranslateMs = 160;
        public const double FormOpenOverlayMs = 160;
        public const double FormCloseMs = 100;
        public const double RouteMarkerMs = 160;
        public const double RouteLineMs = 260;
        public const double SelectionMs = 180;
        public const double CheckResultMs = 120;
        public const double CopyInMs = 80;
        public const double CopyHoldMs = 1000;
        public const double CopyOutMs = 120;
        public const double ReducedMotionOpacityMaxMs = 80;
    }

    public static class MotionFx
    {
        public static IEasingFunction MakeEasing(MotionCurve curve)
        {
            switch (curve)
            {
                case MotionCurve.EaseOut:
                    return new CubicEase { EasingMode = EasingMode.EaseOut };
                case MotionCurve.EaseIn:
                    return new CubicEase { EasingMode = EasingMode.EaseIn };
                case MotionCurve.EaseInOut:
                    return new CubicEase { EasingMode = EasingMode.EaseInOut };
                default:
                    return null;
            }
        }

        public static void AnimateDouble(DependencyObject target, DependencyProperty property, double to, double durationMs,
            MotionCurve curve, MotionSettings settings, string name, Action completed)
        {
            double from = Convert.ToDouble(target.GetValue(property));
            bool applied = settings.AnimationsEnabled && durationMs > 0 && Math.Abs(from - to) > 0.00001;
            settings.Record(name, property.Name, durationMs, curve, from, to, applied);
            if (!applied)
            {
                target.SetValue(property, to);
                if (completed != null) completed();
                return;
            }
            target.SetValue(property, to);
            var animation = new DoubleAnimation
            {
                From = from,
                To = to,
                Duration = TimeSpan.FromMilliseconds(durationMs),
                EasingFunction = MakeEasing(curve),
                FillBehavior = FillBehavior.Stop
            };
            EventHandler handler = null;
            handler = (s, e) =>
            {
                animation.Completed -= handler;
                if (completed != null) completed();
            };
            animation.Completed += handler;
            var element = target as UIElement;
            if (element != null) element.BeginAnimation(property, animation);
            else
            {
                var animatable = target as Animatable;
                if (animatable != null) animatable.BeginAnimation(property, animation);
            }
        }

        public static void AnimateRect(RectangleGeometry geometry, Rect to, double durationMs, MotionCurve curve,
            MotionSettings settings, string name, Action completed)
        {
            Rect from = geometry.Rect;
            bool applied = settings.AnimationsEnabled && durationMs > 0 && from != to;
            settings.Record(name, "Rect", durationMs, curve, from.Width, to.Width, applied);
            if (!applied)
            {
                geometry.Rect = to;
                if (completed != null) completed();
                return;
            }
            geometry.Rect = to;
            var animation = new RectAnimation
            {
                From = from,
                To = to,
                Duration = TimeSpan.FromMilliseconds(durationMs),
                EasingFunction = MakeEasing(curve),
                FillBehavior = FillBehavior.Stop
            };
            EventHandler handler = null;
            handler = (s, e) =>
            {
                animation.Completed -= handler;
                if (completed != null) completed();
            };
            animation.Completed += handler;
            geometry.BeginAnimation(RectangleGeometry.RectProperty, animation);
        }
    }
}
