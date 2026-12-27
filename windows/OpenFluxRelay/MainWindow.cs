using System;
using System.Collections.Generic;
using System.ComponentModel;
using System.Diagnostics;
using System.Globalization;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Automation;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Media.Animation;
using System.Windows.Shapes;
using System.Windows.Threading;

namespace OpenFluxRelay
{
    public partial class MainWindow : Window
    {
        internal class LogEntry
        {
            public string Time;
            public string Text;
            public bool Error;
        }

        private readonly IRelayBackend _backend;
        private readonly ProfileStore _store;
        internal readonly MotionSettings Motion;
        private Grid _root;
        private Grid _overview;

        private TextBlock _routeRoomValue;
        private TextBlock _routeDeviceValue;
        private TextBlock _routeEgressValue;
        private Border _routeLine;
        private RectangleGeometry _routeClip;
        private double _routeProgress;
        private double _lastRouteWidth;
        private bool _routeTargetRunning;
        private int _routeAnimVersion;
        private Border _exitMarker;
        private ScaleTransform _exitScale;

        private StackPanel _profileStack;
        private Canvas _selectionCanvas;
        private Border _selectionMarker;
        private TranslateTransform _selectionTransform;
        private readonly List<RadioButton> _profileRows = new List<RadioButton>();
        private readonly Dictionary<string, Ellipse> _profileDots = new Dictionary<string, Ellipse>();
        private readonly Dictionary<string, TextBlock> _profileNameTexts = new Dictionary<string, TextBlock>();
        private bool _syncingSelection;
        private bool _selectionMarkerPlaced;

        private TextBlock _selectedName;
        private Border _statusPill;
        private TextBlock _statusText;
        private TextBlock _roomLabel;
        private TextBlock _roomDetail;
        private TextBlock _egressLabel;
        private TextBlock _egressDetail;
        private TextBlock _inlineError;
        private Button _createProfileButton;
        private Button _startStopButton;
        private Button _copyButton;
        private Button _serverButton;
        private Button _journalButton;
        private Button _singBoxButton;
        private TextBlock _copyConfirm;
        private DispatcherTimer _copyTimer;
        private int _copyGeneration;

        private string _selectedId;
        private ClientLinkResult _clientLink = new ClientLinkResult { Available = false, Reason = "Профиль не выбран" };
        private CancellationTokenSource _clientLinkCts;
        private bool _closing;
        private double _chromeW;
        private double _chromeH;

        private class ActiveExit
        {
            public string ProfileId;
            public string ProfileName;
            public IExitSession Session;
            public ExitState State;
            public string Error;
            public bool StopRequested;
            public bool StoppedEvent;
            public int Generation;
            public bool ExitHandled;
            public string Transport;
            public string Egress;
        }

        private ActiveExit _active;
        private int _runGeneration;
        private readonly Dictionary<string, string> _lastErrors = new Dictionary<string, string>();

        private readonly List<LogEntry> _logEntries = new List<LogEntry>();
        internal IReadOnlyList<LogEntry> LogEntriesForTest { get { return _logEntries; } }
        internal IReadOnlyList<string> LogTextsForTest { get { return _logEntries.Select(e => (e.Error ? "ERROR: " : "") + e.Text).ToList(); } }
        internal ProfileStore StoreForTest { get { return _store; } }
        internal IRelayBackend BackendForTest { get { return _backend; } }
        internal double ChromeWidthForTest { get { return _chromeW; } }
        internal double ChromeHeightForTest { get { return _chromeH; } }

        public MainWindow(IRelayBackend backend = null, string dataDir = null)
        {
            _backend = backend ?? new CliRelayBackend();
            _store = new ProfileStore(dataDir);
            Motion = new MotionSettings();
            Title = "OpenFlux Relay";
            Background = Theme.Brush("Canvas");
            Foreground = Theme.Brush("Ink");
            FontFamily = new FontFamily("Segoe UI");
            FontSize = 15;
            UseLayoutRounding = true;
            SnapsToDevicePixels = true;
            WindowStartupLocation = WindowStartupLocation.CenterScreen;
            Width = 866;
            Height = 591;
            MinWidth = 650;
            MinHeight = 520;
            SystemParameters.StaticPropertyChanged += OnSystemParametersChanged;
            BuildOverview();
            BuildModals();
            Loaded += OnWindowLoaded;
            Closing += OnWindowClosing;
            PreviewKeyDown += OnWindowPreviewKeyDown;
            LoadProfilesIntoList(true);
        }

        private void OnSystemParametersChanged(object sender, PropertyChangedEventArgs e)
        {
            if (e.PropertyName == "ClientAreaAnimation")
            {
                Motion.UpdateSystemPreference();
            }
        }

        private void OnWindowLoaded(object sender, RoutedEventArgs e)
        {
            if (_chromeW <= 0)
            {
                _chromeW = Math.Max(0, ActualWidth - _root.ActualWidth);
                _chromeH = Math.Max(0, ActualHeight - _root.ActualHeight);
                if (_chromeW > 0) MinWidth = 650 + _chromeW;
                if (_chromeH > 0) MinHeight = 520 + _chromeH;
                Width = 850 + _chromeW;
                Height = 550 + _chromeH;
            }
            UpdateRouteClipForSize();
        }

        internal void SetContentViewportSize(double contentWidth, double contentHeight)
        {
            Width = contentWidth + _chromeW;
            Height = contentHeight + _chromeH;
        }

        private void OnWindowClosing(object sender, CancelEventArgs e)
        {
            if (_closing) return;
            _closing = true;
            try { SystemParameters.StaticPropertyChanged -= OnSystemParametersChanged; } catch { }
            CloseModalInstant();
            var active = _active;
            if (active != null)
            {
                try
                {
                    if (active.Session != null)
                    {
                        try { active.Session.SendStopAsync().Wait(600); } catch { }
                        bool exited = false;
                        try { exited = active.Session.WaitForExitAsync().Wait(5000); } catch { }
                        if (!exited)
                        {
                            try { active.Session.Terminate(); } catch { }
                            try { active.Session.WaitForExitAsync().Wait(2000); } catch { }
                        }
                    }
                }
                catch { }
                _active = null;
            }
        }

        internal void CloseInstantForTest()
        {
            _closing = true;
            try { SystemParameters.StaticPropertyChanged -= OnSystemParametersChanged; } catch { }
            CloseModalInstant();
            var active = _active;
            if (active != null && active.Session != null)
            {
                try { active.Session.SendStopAsync().Wait(300); } catch { }
                try { active.Session.WaitForExitAsync().Wait(4000); } catch { }
                if (!active.Session.HasExited) { try { active.Session.Terminate(); } catch { } }
            }
            _active = null;
            Close();
        }

        private static TextBlock Text(string text, string styleKey, string name = null)
        {
            var tb = new TextBlock { Text = text };
            if (styleKey != null) tb.Style = Theme.Style(styleKey);
            if (name != null) AutomationProperties.SetName(tb, name);
            return tb;
        }

        private static Path IconPath(string data, double width, double height, double thickness)
        {
            return new Path
            {
                Data = Geometry.Parse(data),
                Width = width,
                Height = height,
                Stretch = Stretch.Uniform,
                Stroke = Theme.Brush("Emerald"),
                StrokeThickness = thickness,
                StrokeLineJoin = PenLineJoin.Round
            };
        }

        private static Border RouteNodeBorder(UIElement child)
        {
            var b = new Border { Style = Theme.Style("RouteNode") };
            b.Child = child;
            return b;
        }

        private void BuildOverview()
        {
            _root = new Grid
            {
                MinWidth = 650,
                MinHeight = 520,
                Background = Theme.Brush("Canvas"),
                UseLayoutRounding = true,
                SnapsToDevicePixels = true
            };
            Content = _root;

            _overview = new Grid { Margin = new Thickness(28, 22, 28, 12) };
            _overview.RowDefinitions.Add(new RowDefinition { Height = new GridLength(58) });
            _overview.RowDefinitions.Add(new RowDefinition { Height = new GridLength(115) });
            _overview.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
            _overview.RowDefinitions.Add(new RowDefinition { Height = new GridLength(41) });

            var header = new Grid();
            var heading = Text("OpenFlux Relay", "Heading");
            heading.VerticalAlignment = VerticalAlignment.Top;
            header.Children.Add(heading);
            _serverButton = new Button
            {
                Content = "Настроить сервер",
                Style = Theme.Style("ServerAction"),
                HorizontalAlignment = HorizontalAlignment.Right,
                VerticalAlignment = VerticalAlignment.Top,
                Margin = new Thickness(0, 1, 0, 0)
            };
            AutomationProperties.SetName(_serverButton, "Настроить сервер");
            _serverButton.Click += (s, e) => OpenServerSetup();
            header.Children.Add(_serverButton);
            Grid.SetRow(header, 0);
            _overview.Children.Add(header);

            var routeCard = new Border { Style = Theme.Style("Card"), Padding = new Thickness(18, 12, 18, 12), Margin = new Thickness(0, 0, 0, 11) };
            var routeGrid = new Grid();
            routeGrid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            routeGrid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            routeGrid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1.25, GridUnitType.Star) });
            routeGrid.RowDefinitions.Add(new RowDefinition { Height = new GridLength(19) });
            routeGrid.RowDefinitions.Add(new RowDefinition { Height = new GridLength(32) });
            routeGrid.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });

            var lineHost = new Grid
            {
                Margin = new Thickness(10, 0, 0, 0),
                VerticalAlignment = VerticalAlignment.Center,
                Height = 2
            };
            _routeLine = new Border { Background = Theme.Brush("Emerald"), Height = 2, HorizontalAlignment = HorizontalAlignment.Stretch };
            _routeClip = new RectangleGeometry(new Rect(0, 0, 0, 2));
            _routeLine.Clip = _routeClip;
            _routeLine.SizeChanged += (s, e) => UpdateRouteClipForSize();
            lineHost.Children.Add(_routeLine);
            Grid.SetRow(lineHost, 1);
            Grid.SetColumnSpan(lineHost, 3);
            routeGrid.Children.Add(lineHost);

            var l1 = Text("Комната", "NodeLabel");
            routeGrid.Children.Add(l1);
            var l2 = Text("Устройство", "NodeLabel");
            Grid.SetColumn(l2, 1);
            routeGrid.Children.Add(l2);
            var l3 = Text("Выход", "NodeLabel");
            Grid.SetColumn(l3, 2);
            routeGrid.Children.Add(l3);

            var roomIcon = IconPath("M 2,1 L 8,1 11,4 11,13 2,13 Z M 8,1 L 8,4 11,4 M 4,7 L 9,7", 10, 11, 1.4);
            var roomNode = RouteNodeBorder(roomIcon);
            Grid.SetRow(roomNode, 1);
            routeGrid.Children.Add(roomNode);

            var deviceIcon = IconPath("M 1,2 L 14,2 14,10 1,10 Z M 7.5,10 L 7.5,13 M 4,13 L 11,13", 12, 12, 1.4);
            var deviceNode = RouteNodeBorder(deviceIcon);
            Grid.SetRow(deviceNode, 1);
            Grid.SetColumn(deviceNode, 1);
            routeGrid.Children.Add(deviceNode);

            _exitMarker = new Border
            {
                Width = 23,
                Height = 23,
                CornerRadius = new CornerRadius(5),
                Background = Theme.Brush("Coral"),
                HorizontalAlignment = HorizontalAlignment.Left,
                VerticalAlignment = VerticalAlignment.Center,
                Opacity = 0.9,
                RenderTransformOrigin = new Point(0.5, 0.5),
                Child = new Path
                {
                    Data = Geometry.Parse("M 1,7 L 12,7 M 7,2 L 12,7 7,12"),
                    Width = 11,
                    Height = 11,
                    Stretch = Stretch.Uniform,
                    Stroke = Theme.Brush("Ink"),
                    StrokeThickness = 1.5,
                    StrokeLineJoin = PenLineJoin.Round,
                    HorizontalAlignment = HorizontalAlignment.Center,
                    VerticalAlignment = VerticalAlignment.Center
                }
            };
            _exitScale = new ScaleTransform(0.9, 0.9);
            _exitMarker.RenderTransform = _exitScale;
            Grid.SetRow(_exitMarker, 1);
            Grid.SetColumn(_exitMarker, 2);
            routeGrid.Children.Add(_exitMarker);

            var dot = new Ellipse
            {
                Width = 7,
                Height = 7,
                HorizontalAlignment = HorizontalAlignment.Right,
                VerticalAlignment = VerticalAlignment.Center,
                Fill = Theme.Brush("Paper"),
                Stroke = Theme.Brush("Emerald"),
                StrokeThickness = 2
            };
            Grid.SetRow(dot, 1);
            Grid.SetColumn(dot, 2);
            routeGrid.Children.Add(dot);

            _routeRoomValue = Text("", "RouteValue");
            _routeRoomValue.Margin = new Thickness(0, 3, 0, 0);
            _routeRoomValue.VerticalAlignment = VerticalAlignment.Top;
            Grid.SetRow(_routeRoomValue, 2);
            routeGrid.Children.Add(_routeRoomValue);
            _routeDeviceValue = Text("Этот ПК", "RouteValue");
            _routeDeviceValue.Margin = new Thickness(0, 3, 0, 0);
            _routeDeviceValue.VerticalAlignment = VerticalAlignment.Top;
            Grid.SetRow(_routeDeviceValue, 2);
            Grid.SetColumn(_routeDeviceValue, 1);
            routeGrid.Children.Add(_routeDeviceValue);
            _routeEgressValue = Text("", "RouteValue");
            _routeEgressValue.Margin = new Thickness(0, 3, 0, 0);
            _routeEgressValue.VerticalAlignment = VerticalAlignment.Top;
            Grid.SetRow(_routeEgressValue, 2);
            Grid.SetColumn(_routeEgressValue, 2);
            routeGrid.Children.Add(_routeEgressValue);

            routeCard.Child = routeGrid;
            Grid.SetRow(routeCard, 1);
            _overview.Children.Add(routeCard);

            var body = new Grid { Margin = new Thickness(0, 2, 0, 0) };
            body.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(214) });
            body.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(16) });
            body.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });

            var listCard = new Border { Style = Theme.Style("Card"), Padding = new Thickness(14) };
            var listGrid = new Grid();
            listGrid.RowDefinitions.Add(new RowDefinition { Height = new GridLength(30) });
            listGrid.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
            listGrid.RowDefinitions.Add(new RowDefinition { Height = new GridLength(41) });
            var listHeader = Text("Профили выхода", "Section");
            listGrid.Children.Add(listHeader);
            var scroll = new ScrollViewer
            {
                Margin = new Thickness(0, 3, 0, 12),
                VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
                HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
                Focusable = false
            };
            var listHost = new Grid();
            _selectionCanvas = new Canvas { IsHitTestVisible = false };
            _selectionMarker = new Border
            {
                Width = 3,
                Height = 24,
                CornerRadius = new CornerRadius(2),
                Background = Theme.Brush("Emerald"),
                Visibility = Visibility.Collapsed
            };
            _selectionTransform = new TranslateTransform(0, 0);
            _selectionMarker.RenderTransform = _selectionTransform;
            Canvas.SetLeft(_selectionMarker, 5);
            Canvas.SetTop(_selectionMarker, 0);
            _selectionCanvas.Children.Add(_selectionMarker);
            _profileStack = new StackPanel();
            listHost.Children.Add(_selectionCanvas);
            listHost.Children.Add(_profileStack);
            scroll.Content = listHost;
            Grid.SetRow(scroll, 1);
            listGrid.Children.Add(scroll);
            _createProfileButton = new Button
            {
                Content = "＋  Создать профиль",
                Style = Theme.Style("Primary"),
                Height = 41,
                Padding = new Thickness(8, 0, 8, 0)
            };
            AutomationProperties.SetName(_createProfileButton, "Создать профиль");
            _createProfileButton.Click += (s, e) => OpenProfileEditor();
            Grid.SetRow(_createProfileButton, 2);
            listGrid.Children.Add(_createProfileButton);
            listCard.Child = listGrid;
            body.Children.Add(listCard);

            var detailCard = new Border { Style = Theme.Style("Card"), Padding = new Thickness(18, 14, 18, 14) };
            var detailGrid = new Grid();
            detailGrid.RowDefinitions.Add(new RowDefinition { Height = new GridLength(38) });
            detailGrid.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
            detailGrid.RowDefinitions.Add(new RowDefinition { Height = new GridLength(42) });

            var detailTop = new Grid();
            _selectedName = Text("", "Title");
            _selectedName.TextTrimming = TextTrimming.CharacterEllipsis;
            _selectedName.VerticalAlignment = VerticalAlignment.Top;
            detailTop.Children.Add(_selectedName);
            _statusPill = new Border
            {
                CornerRadius = new CornerRadius(12),
                Padding = new Thickness(9, 4, 9, 4),
                HorizontalAlignment = HorizontalAlignment.Right,
                VerticalAlignment = VerticalAlignment.Top,
                Background = Theme.Brush("Soft")
            };
            _statusText = new TextBlock
            {
                Text = "Остановлено",
                FontSize = 13,
                FontWeight = FontWeights.SemiBold,
                Foreground = Theme.Brush("Emerald")
            };
            AutomationProperties.SetLiveSetting(_statusText, AutomationLiveSetting.Polite);
            _statusPill.Child = _statusText;
            detailTop.Children.Add(_statusPill);
            Grid.SetRow(detailTop, 0);
            detailGrid.Children.Add(detailTop);

            var detailBody = new StackPanel { Margin = new Thickness(0, 8, 0, 8) };
            _roomLabel = Text("", "NodeLabel");
            detailBody.Children.Add(_roomLabel);
            _roomDetail = new TextBlock { FontFamily = new FontFamily("Cascadia Mono, Consolas"), FontSize = 14, Margin = new Thickness(0, 4, 0, 15), TextTrimming = TextTrimming.CharacterEllipsis };
            detailBody.Children.Add(_roomDetail);
            _egressLabel = Text("", "NodeLabel");
            detailBody.Children.Add(_egressLabel);
            _egressDetail = new TextBlock { FontFamily = new FontFamily("Cascadia Mono, Consolas"), FontSize = 14, Margin = new Thickness(0, 4, 0, 0), TextWrapping = TextWrapping.Wrap };
            detailBody.Children.Add(_egressDetail);
            _inlineError = new TextBlock { Foreground = Theme.Brush("DangerInk"), FontSize = 13, TextWrapping = TextWrapping.Wrap, Margin = new Thickness(0, 10, 0, 0), Visibility = Visibility.Collapsed };
            detailBody.Children.Add(_inlineError);
            Grid.SetRow(detailBody, 1);
            detailGrid.Children.Add(detailBody);

            var actions = new StackPanel { Orientation = Orientation.Horizontal, VerticalAlignment = VerticalAlignment.Bottom };
            _startStopButton = new Button
            {
                Content = "Запустить",
                Style = Theme.Style("Primary"),
                Height = 37,
                Padding = new Thickness(10, 0, 10, 0),
                Margin = new Thickness(0, 0, 8, 0)
            };
            AutomationProperties.SetName(_startStopButton, "Запустить или остановить профиль");
            _startStopButton.Click += async (s, e) => await OnStartStopClickAsync();
            actions.Children.Add(_startStopButton);
            _copyButton = new Button
            {
                Content = "Копировать для клиента",
                Style = Theme.Style("Action"),
                Height = 37,
                Padding = new Thickness(10, 0, 10, 0)
            };
            AutomationProperties.SetName(_copyButton, "Копировать для клиента");
            _copyButton.Click += (s, e) => OnCopyClientClick();
            actions.Children.Add(_copyButton);
            Grid.SetRow(actions, 2);
            detailGrid.Children.Add(actions);

            _copyConfirm = new TextBlock
            {
                Text = "Скопировано",
                Foreground = Theme.Brush("Emerald"),
                FontWeight = FontWeights.SemiBold,
                FontSize = 13,
                HorizontalAlignment = HorizontalAlignment.Right,
                VerticalAlignment = VerticalAlignment.Bottom,
                Margin = new Thickness(0, 0, 4, 47),
                Opacity = 0,
                Visibility = Visibility.Collapsed,
                IsHitTestVisible = false
            };
            AutomationProperties.SetLiveSetting(_copyConfirm, AutomationLiveSetting.Polite);
            Panel.SetZIndex(_copyConfirm, 5);
            Grid.SetRow(_copyConfirm, 1);
            detailGrid.Children.Add(_copyConfirm);

            detailCard.Child = detailGrid;
            Grid.SetColumn(detailCard, 2);
            body.Children.Add(detailCard);
            Grid.SetRow(body, 2);
            _overview.Children.Add(body);

            var footer = new Grid();
            var footerLinks = new StackPanel { Orientation = Orientation.Horizontal, HorizontalAlignment = HorizontalAlignment.Right, VerticalAlignment = VerticalAlignment.Center };
            _singBoxButton = new Button { Content = "sing-box", Style = Theme.Style("FooterLink"), Margin = new Thickness(0, 0, 10, 0) };
            AutomationProperties.SetName(_singBoxButton, "Внешний sing-box");
            _singBoxButton.Click += (s, e) => OpenSingBox();
            footerLinks.Children.Add(_singBoxButton);
            _journalButton = new Button { Content = "Журнал", Style = Theme.Style("FooterLink") };
            AutomationProperties.SetName(_journalButton, "Журнал");
            _journalButton.Click += (s, e) => OpenJournal();
            footerLinks.Children.Add(_journalButton);
            footer.Children.Add(footerLinks);
            Grid.SetRow(footer, 3);
            _overview.Children.Add(footer);

            _root.Children.Add(_overview);
        }

        private void OnWindowPreviewKeyDown(object sender, KeyEventArgs e)
        {
            if (e.Key == Key.Escape && _modalVisible)
            {
                CloseModal();
                e.Handled = true;
            }
        }

        private void UpdateRouteClipForSize()
        {
            if (_routeLine == null || _routeClip == null) return;
            double width = _routeLine.ActualWidth;
            if (width <= 0) return;
            if (_lastRouteWidth > 0 && Math.Abs(width - _lastRouteWidth) > 0.01 && _routeClip.Rect.Width > 0)
            {
                _routeProgress = Math.Max(0, Math.Min(1, _routeClip.Rect.Width / _lastRouteWidth));
            }
            _lastRouteWidth = width;
            _routeClip.Rect = new Rect(0, 0, width * Math.Max(0, Math.Min(1, _routeProgress)), 2);
        }

        private void AnimateRouteLine(double targetProgress, double ms, MotionCurve curve, string name, Action completed)
        {
            double width = _routeLine != null ? _routeLine.ActualWidth : 0;
            if (width <= 0) width = _lastRouteWidth;
            if (width <= 0)
            {
                _routeProgress = targetProgress;
                if (completed != null) completed();
                return;
            }
            _lastRouteWidth = width;
            var currentRect = _routeClip.Rect;
            double currentProgress = Math.Max(0, Math.Min(1, currentRect.Width / width));
            _routeProgress = targetProgress;
            var targetRect = new Rect(0, 0, width * targetProgress, 2);
            MotionFx.AnimateRect(_routeClip, targetRect, ms, curve, Motion, name, completed);
        }

        private void SetRouteRunning(bool running)
        {
            if (_routeLine == null) return;
            if (_routeTargetRunning == running && ((running && _exitMarker.Opacity >= 0.999 && _routeProgress >= 0.999) || (!running && _exitMarker.Opacity <= 0.901 && _routeProgress <= 0.001)))
                return;
            _routeTargetRunning = running;
            int version = ++_routeAnimVersion;
            if (running)
            {
                Action lineDone = () =>
                {
                    if (version == _routeAnimVersion && _routeTargetRunning) _routeProgress = 1;
                };
                if (!Motion.AnimationsEnabled)
                {
                    _routeProgress = 1;
                    _exitMarker.Opacity = 1;
                    _exitScale.ScaleX = 1;
                    _exitScale.ScaleY = 1;
                    UpdateRouteClipForSize();
                    return;
                }
                int markerDone = 0;
                Action onMarkerPart = () =>
                {
                    markerDone++;
                    if (markerDone < 2) return;
                    if (version != _routeAnimVersion || !_routeTargetRunning) return;
                    AnimateRouteLine(1, MotionSpec.RouteLineMs, MotionCurve.EaseOut, "route-line", lineDone);
                };
                MotionFx.AnimateDouble(_exitMarker, UIElement.OpacityProperty, 1, MotionSpec.RouteMarkerMs, MotionCurve.EaseOut, Motion, "route-marker", onMarkerPart);
                MotionFx.AnimateDouble(_exitScale, ScaleTransform.ScaleXProperty, 1, MotionSpec.RouteMarkerMs, MotionCurve.EaseOut, Motion, "route-marker-scale", onMarkerPart);
                MotionFx.AnimateDouble(_exitScale, ScaleTransform.ScaleYProperty, 1, MotionSpec.RouteMarkerMs, MotionCurve.EaseOut, Motion, "route-marker-scale", null);
            }
            else
            {
                if (!Motion.AnimationsEnabled)
                {
                    _routeProgress = 0;
                    _exitMarker.Opacity = 0.9;
                    _exitScale.ScaleX = 0.9;
                    _exitScale.ScaleY = 0.9;
                    UpdateRouteClipForSize();
                    return;
                }
                AnimateRouteLine(0, MotionSpec.RouteLineMs, MotionCurve.EaseOut, "route-line", () =>
                {
                    if (version != _routeAnimVersion || _routeTargetRunning) return;
                    int markerDone = 0;
                    Action onMarkerPart = () =>
                    {
                        markerDone++;
                    };
                    MotionFx.AnimateDouble(_exitMarker, UIElement.OpacityProperty, 0.9, MotionSpec.RouteMarkerMs, MotionCurve.EaseOut, Motion, "route-marker", onMarkerPart);
                    MotionFx.AnimateDouble(_exitScale, ScaleTransform.ScaleXProperty, 0.9, MotionSpec.RouteMarkerMs, MotionCurve.EaseOut, Motion, "route-marker-scale", onMarkerPart);
                    MotionFx.AnimateDouble(_exitScale, ScaleTransform.ScaleYProperty, 0.9, MotionSpec.RouteMarkerMs, MotionCurve.EaseOut, Motion, "route-marker-scale", null);
                });
            }
        }

        private void LoadProfilesIntoList(bool selectStoreSelection)
        {
            _syncingSelection = true;
            _profileStack.Children.Clear();
            _profileRows.Clear();
            _profileDots.Clear();
            _profileNameTexts.Clear();
            var selected = selectStoreSelection ? _store.SelectedProfile : null;
            if (selected == null && _store.Data.Profiles.Count > 0) selected = _store.Data.Profiles[0];
            _selectedId = selected != null ? selected.Id : null;
            foreach (var p in _store.Data.Profiles)
            {
                var row = new RadioButton
                {
                    Style = Theme.Style("ProfileRowItem"),
                    GroupName = "RelayProfiles",
                    Tag = p.Id,
                    IsChecked = p.Id == _selectedId,
                    Padding = new Thickness(12, 0, 12, 0)
                };
                AutomationProperties.SetName(row, "Профиль " + p.Name);
                var content = new Grid();
                content.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
                content.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(14) });
                var name = new TextBlock { Text = p.Name, FontWeight = FontWeights.SemiBold, VerticalAlignment = VerticalAlignment.Center, TextTrimming = TextTrimming.CharacterEllipsis, Margin = new Thickness(0, 0, 6, 0) };
                content.Children.Add(name);
                var dot = new Ellipse { Width = 7, Height = 7, HorizontalAlignment = HorizontalAlignment.Right, VerticalAlignment = VerticalAlignment.Center, Fill = Theme.Brush("MutedDot") };
                Grid.SetColumn(dot, 1);
                content.Children.Add(dot);
                row.Content = content;
                row.Checked += OnProfileRowChecked;
                _profileRows.Add(row);
                _profileDots[p.Id] = dot;
                _profileNameTexts[p.Id] = name;
                _profileStack.Children.Add(row);
            }
            _syncingSelection = false;
            if (_selectedId != null)
            {
                _store.SelectProfile(_selectedId);
                var row = _profileRows.FirstOrDefault(r => (string)r.Tag == _selectedId);
                if (row != null) row.IsChecked = true;
            }
            UpdateSelectionMarker(false, true);
            UpdateSelectedUi(false);
            RefreshClientLink(_selectedId);
        }

        private void OnProfileRowChecked(object sender, RoutedEventArgs e)
        {
            if (_syncingSelection) return;
            var row = sender as RadioButton;
            if (row == null) return;
            var id = (string)row.Tag;
            if (string.IsNullOrEmpty(id) || id == _selectedId) return;
            SelectProfile(id, true);
        }

        private void SelectProfile(string id, bool animate)
        {
            if (string.IsNullOrEmpty(id) || id == _selectedId) return;
            var profile = _store.Data.Profiles.FirstOrDefault(p => p.Id == id);
            if (profile == null) return;
            _selectedId = id;
            _syncingSelection = true;
            foreach (var r in _profileRows)
            {
                r.IsChecked = (string)r.Tag == id;
            }
            _syncingSelection = false;
            _store.SelectProfile(id);
            UpdateSelectionMarker(animate, false);
            UpdateSelectedUi(animate);
            RefreshClientLink(id);
            if (_active != null && _active.ProfileId != id)
            {
                Log("Выбран профиль «" + profile.Name + "»; предыдущий профиль останавливается");
                StopActiveAsync();
            }
        }

        private void UpdateSelectionMarker(bool animate, bool reset)
        {
            if (_selectionMarker == null) return;
            int index = _store.Data.Profiles.FindIndex(p => p.Id == _selectedId);
            if (index < 0)
            {
                _selectionMarker.Visibility = Visibility.Collapsed;
                _selectionMarkerPlaced = false;
                return;
            }
            _selectionMarker.Visibility = Visibility.Visible;
            double targetY = index * 44 + 8;
            if (reset || !_selectionMarkerPlaced)
            {
                _selectionTransform.Y = targetY;
                _selectionMarkerPlaced = true;
                return;
            }
            if (animate)
            {
                MotionFx.AnimateDouble(_selectionTransform, TranslateTransform.YProperty, targetY, MotionSpec.SelectionMs, MotionCurve.EaseInOut, Motion, "selection-marker", null);
            }
            else
            {
                _selectionTransform.Y = targetY;
            }
        }

        private ExitState CurrentSelectedState(out string error)
        {
            error = null;
            if (_selectedId == null) return ExitState.Stopped;
            if (_active != null && _active.ProfileId == _selectedId)
            {
                error = _active.Error;
                return _active.State;
            }
            string last;
            if (_lastErrors.TryGetValue(_selectedId, out last))
            {
                error = last;
                return ExitState.Error;
            }
            return ExitState.Stopped;
        }

        private void UpdateSelectedUi(bool animateRoute)
        {
            var profile = _store.Data.Profiles.FirstOrDefault(p => p.Id == _selectedId);
            bool hasProfile = profile != null;
            _selectedName.Text = hasProfile ? profile.Name : "Профиль не выбран";
            if (!hasProfile)
            {
                _statusPill.Visibility = Visibility.Collapsed;
                _roomLabel.Text = "";
                _roomDetail.Text = "";
                _egressLabel.Text = "";
                _egressDetail.Text = "";
                _inlineError.Visibility = Visibility.Collapsed;
                _routeRoomValue.Text = "";
                _routeEgressValue.Text = "";
                _startStopButton.IsEnabled = false;
                _startStopButton.Content = "Запустить";
                _startStopButton.Style = Theme.Style("Primary");
                _copyButton.IsEnabled = false;
                _copyButton.ToolTip = "Профиль не выбран";
                SetRouteRunning(false);
                UpdateRowDots();
                return;
            }
            _statusPill.Visibility = Visibility.Visible;
            string error;
            var state = CurrentSelectedState(out error);
            var server = _store.FindServer(profile.ServerId);
            bool naive = profile.Egress == "naive";

            _roomLabel.Text = TransportCatalog.RoomTitle(profile);
            _roomDetail.Text = TransportCatalog.RoomSummary(profile);
            _roomDetail.ToolTip = _roomDetail.Text;
            if (naive)
            {
                _egressLabel.Text = "Интернет через свой сервер";
                _egressDetail.Text = TransportCatalog.NaiveEndpointSummary(server);
                _routeEgressValue.Text = "Свой сервер · Naive+QUIC";
            }
            else
            {
                _egressLabel.Text = "Интернет через этот ПК";
                _egressDetail.Text = "Прямой выход через сеть ПК";
                _routeEgressValue.Text = "Через этот ПК";
            }
            _routeRoomValue.Text = TransportCatalog.LabelFor(profile.Transport);
            _routeRoomValue.ToolTip = _routeRoomValue.Text;

            string statusText;
            switch (state)
            {
                case ExitState.Running: statusText = "Работает"; break;
                case ExitState.Starting: statusText = "Запуск…"; break;
                case ExitState.Stopping: statusText = "Остановка…"; break;
                case ExitState.Error: statusText = "Ошибка"; break;
                default: statusText = "Остановлено"; break;
            }
            _statusText.Text = statusText;
            AutomationProperties.SetName(_statusPill, "Состояние: " + statusText);
            switch (state)
            {
                case ExitState.Running:
                    _statusPill.Background = Theme.Brush("Soft");
                    _statusText.Foreground = Theme.Brush("Emerald");
                    break;
                case ExitState.Starting:
                case ExitState.Stopping:
                    _statusPill.Background = Theme.Brush("WarnSoft");
                    _statusText.Foreground = Theme.Brush("WarnInk");
                    break;
                case ExitState.Error:
                    _statusPill.Background = Theme.Brush("DangerSoft");
                    _statusText.Foreground = Theme.Brush("DangerInk");
                    break;
                default:
                    _statusPill.Background = new SolidColorBrush(Color.FromRgb(0xEE, 0xEA, 0xE0));
                    _statusText.Foreground = Theme.Brush("Muted");
                    break;
            }
            if (state == ExitState.Error && !string.IsNullOrWhiteSpace(error))
            {
                _inlineError.Text = error;
                _inlineError.ToolTip = error;
                _inlineError.Visibility = Visibility.Visible;
            }
            else
            {
                _inlineError.Text = "";
                _inlineError.ToolTip = null;
                _inlineError.Visibility = Visibility.Collapsed;
            }

            bool activeOther = _active != null && _active.ProfileId != profile.Id;
            bool activeThis = _active != null && _active.ProfileId == profile.Id;
            if (activeThis && (state == ExitState.Running || state == ExitState.Starting))
            {
                _startStopButton.Content = "Остановить";
                _startStopButton.Style = Theme.Style("DangerAction");
                _startStopButton.IsEnabled = true;
                _startStopButton.ToolTip = state == ExitState.Starting ? "Отменить запуск" : "Остановить выход";
            }
            else if (activeThis && state == ExitState.Stopping)
            {
                _startStopButton.Content = "Остановка…";
                _startStopButton.Style = Theme.Style("DangerAction");
                _startStopButton.IsEnabled = false;
                _startStopButton.ToolTip = null;
            }
            else
            {
                _startStopButton.Content = "Запустить";
                _startStopButton.Style = Theme.Style("Primary");
                _startStopButton.IsEnabled = !activeOther && !_closing;
                _startStopButton.ToolTip = activeOther ? "Останавливается предыдущий профиль…" : "Запустить выбранный профиль";
            }
            _copyButton.IsEnabled = _clientLink != null && _clientLink.Available;
            _copyButton.ToolTip = _clientLink != null && _clientLink.Available
                ? "Скопировать ссылку для клиента"
                : (_clientLink != null && !string.IsNullOrWhiteSpace(_clientLink.Reason) ? _clientLink.Reason : "Формат клиентской ссылки не подтверждён");
            UpdateRowDots();
            SetRouteRunning(state == ExitState.Running);
        }

        private void UpdateRowDots()
        {
            foreach (var kv in _profileDots)
            {
                var id = kv.Key;
                var dot = kv.Value;
                var color = Theme.Brush("MutedDot");
                if (_active != null && _active.ProfileId == id)
                {
                    switch (_active.State)
                    {
                        case ExitState.Running: color = Theme.Brush("Emerald"); break;
                        case ExitState.Starting:
                        case ExitState.Stopping: color = Theme.Brush("WarnInk"); break;
                        case ExitState.Error: color = Theme.Brush("DangerInk"); break;
                    }
                }
                else if (_lastErrors.ContainsKey(id)) color = Theme.Brush("DangerInk");
                dot.Fill = color;
            }
        }

        private async void RefreshClientLink(string id)
        {
            if (_clientLinkCts != null) { try { _clientLinkCts.Cancel(); } catch { } _clientLinkCts.Dispose(); _clientLinkCts = null; }
            _clientLink = new ClientLinkResult { Available = false, Reason = "Проверка клиентского формата…" };
            _copyButton.IsEnabled = false;
            _copyButton.ToolTip = _clientLink.Reason;
            if (string.IsNullOrEmpty(id)) return;
            var profile = _store.Data.Profiles.FirstOrDefault(p => p.Id == id);
            if (profile == null) return;
            var cts = new CancellationTokenSource();
            _clientLinkCts = cts;
            string json = TransportCatalog.BuildGoProfileJson(profile, null, false);
            try
            {
                var res = await _backend.GetClientLinkAsync(json, cts.Token);
                RunOnUi(() =>
                {
                    if (cts.IsCancellationRequested || _selectedId != id) return;
                    _clientLink = res ?? new ClientLinkResult { Available = false, Reason = "Формат клиентской ссылки не подтверждён" };
                    if (_clientLink.Available) _clientLink.Link = _clientLink.Link ?? "";
                    UpdateSelectedUi(false);
                });
            }
            catch (Exception ex)
            {
                RunOnUi(() =>
                {
                    if (cts.IsCancellationRequested || _selectedId != id) return;
                    _clientLink = new ClientLinkResult { Available = false, Reason = Redaction.Clean(ex.Message) };
                    UpdateSelectedUi(false);
                });
            }
        }

        private void OnCopyClientClick()
        {
            if (_clientLink == null || !_clientLink.Available || string.IsNullOrEmpty(_clientLink.Link)) return;
            try
            {
                Clipboard.SetDataObject(_clientLink.Link, true);
                bool ok = Clipboard.ContainsText() && Clipboard.GetText() == _clientLink.Link;
                if (!ok)
                {
                    LogError("Не удалось подтвердить запись ссылки в буфер обмена");
                    return;
                }
                Log("Ссылка для клиента скопирована в буфер обмена");
                ShowCopyConfirmation();
            }
            catch (Exception ex)
            {
                LogError("Не удалось скопировать ссылку для клиента: " + Redaction.Clean(ex.Message));
            }
        }

        private void ShowCopyConfirmation()
        {
            int gen = ++_copyGeneration;
            if (_copyTimer == null)
            {
                _copyTimer = new DispatcherTimer();
                _copyTimer.Tick += OnCopyTimerTick;
            }
            _copyTimer.Stop();
            _copyTimer.Interval = TimeSpan.FromMilliseconds(MotionSpec.CopyHoldMs);
            _copyTimer.Start();
            bool visible = _copyConfirm.Visibility == Visibility.Visible && _copyConfirm.Opacity > 0.99;
            _copyConfirm.Visibility = Visibility.Visible;
            if (visible)
            {
                _copyConfirm.Opacity = 1;
                return;
            }
            double inMs = Motion.AnimationsEnabled ? MotionSpec.CopyInMs : Math.Min(60, MotionSpec.ReducedMotionOpacityMaxMs);
            MotionFx.AnimateDouble(_copyConfirm, UIElement.OpacityProperty, 1, inMs, MotionCurve.EaseOut, Motion, "copy-confirm-in", null);
        }

        private void OnCopyTimerTick(object sender, EventArgs e)
        {
            if (_copyTimer != null) _copyTimer.Stop();
            FadeOutCopyConfirmation();
        }

        private void FadeOutCopyConfirmation()
        {
            if (_copyConfirm.Visibility != Visibility.Visible) return;
            double outMs = Motion.AnimationsEnabled ? MotionSpec.CopyOutMs : Math.Min(60, MotionSpec.ReducedMotionOpacityMaxMs);
            int gen = _copyGeneration;
            if (!Motion.AnimationsEnabled)
            {
                _copyConfirm.Opacity = 0;
                _copyConfirm.Visibility = Visibility.Collapsed;
                return;
            }
            MotionFx.AnimateDouble(_copyConfirm, UIElement.OpacityProperty, 0, outMs, MotionCurve.Linear, Motion, "copy-confirm-out", () =>
            {
                if (gen == _copyGeneration && _copyTimer != null && !_copyTimer.IsEnabled)
                {
                    _copyConfirm.Visibility = Visibility.Collapsed;
                }
            });
        }

        private void Log(string message)
        {
            LogInternal(message, false);
        }

        private void LogError(string message)
        {
            LogInternal(message, true);
        }

        private void LogInternal(string message, bool error)
        {
            if (_closing && error) return;
            var clean = Redaction.Clean(message ?? "");
            if (clean.Length > 1200) clean = clean.Substring(0, 1197) + "...";
            var entry = new LogEntry { Time = DateTime.Now.ToString("HH:mm:ss"), Text = clean, Error = error };
            _logEntries.Add(entry);
            if (_logEntries.Count > 1000) _logEntries.RemoveAt(0);
            RefreshJournalIfOpen();
        }

        private void RunOnUi(Action action)
        {
            if (_closing) return;
            if (Dispatcher.CheckAccess()) action();
            else Dispatcher.BeginInvoke(new Action(action));
        }

        private async Task OnStartStopClickAsync()
        {
            if (_selectedId == null) return;
            if (_active != null && _active.ProfileId == _selectedId)
            {
                if (_active.State == ExitState.Starting || _active.State == ExitState.Running)
                {
                    StopActiveAsync();
                }
                return;
            }
            await StartSelectedAsync();
        }

        private async Task StartSelectedAsync()
        {
            if (_active != null) return;
            var profile = _store.Data.Profiles.FirstOrDefault(p => p.Id == _selectedId);
            if (profile == null) return;
            var server = _store.FindServer(profile.ServerId);
            if (profile.Egress == "naive" && (server == null || string.IsNullOrWhiteSpace(server.NaiveUri)))
            {
                SetProfileError(profile.Id, "Сервер Naive+QUIC не настроен. Выполните «Настроить сервер» и выберите сервер в профиле.");
                return;
            }
            _lastErrors.Remove(profile.Id);
            int gen = ++_runGeneration;
            var active = new ActiveExit
            {
                ProfileId = profile.Id,
                ProfileName = profile.Name,
                State = ExitState.Starting,
                Generation = gen
            };
            _active = active;
            string egressText = profile.Egress == "naive" ? "свой сервер Naive+QUIC" : "через этот ПК";
            Log("Запуск профиля «" + profile.Name + "» (" + TransportCatalog.LabelFor(profile.Transport) + ", " + egressText + ")");
            UpdateSelectedUi(true);
            string request;
            try
            {
                request = TransportCatalog.BuildControlRequest(profile, server, profile.Name);
            }
            catch (Exception ex)
            {
                _active = null;
                SetProfileError(profile.Id, "Не удалось подготовить профиль: " + Redaction.Clean(ex.Message));
                return;
            }
            try
            {
                var session = await _backend.StartExitAsync(request,
                    ev => RunOnUi(() => HandleExitEvent(active, gen, ev)),
                    code => RunOnUi(() => HandleExit(active, gen, code)),
                    CancellationToken.None);
                active.Session = session;
                if (active.StopRequested)
                {
                    await RequestStopAsync(active);
                }
            }
            catch (Exception ex)
            {
                if (ReferenceEquals(_active, active))
                {
                    _active = null;
                    SetProfileError(profile.Id, "Не удалось запустить openflux-relay: " + Redaction.Clean(ex.Message));
                    if (active.Session != null) active.Session.Dispose();
                }
            }
        }

        private void HandleExitEvent(ActiveExit active, int gen, ExitEvent ev)
        {
            if (_closing) return;
            if (!ReferenceEquals(_active, active) || active.Generation != gen || ev == null) return;
            switch ((ev.Event ?? "").ToLowerInvariant())
            {
                case "ready":
                    {
                        active.Transport = ev.Transport;
                        active.Egress = ev.Egress;
                        if (active.StopRequested || active.State == ExitState.Stopping)
                        {
                            Log("Ядро готово, выполняется остановка профиля «" + active.ProfileName + "»");
                            return;
                        }
                        if (active.State == ExitState.Starting)
                        {
                            active.State = ExitState.Running;
                            string detail = "Профиль «" + active.ProfileName + "» работает: готовность подтверждена ядром";
                            if (!string.IsNullOrEmpty(ev.Transport)) detail += " (" + ev.Transport + (string.IsNullOrEmpty(ev.Mode) ? "" : ", " + ev.Mode) + (string.IsNullOrEmpty(ev.Egress) ? "" : ", egress=" + ev.Egress) + ")";
                            Log(detail);
                            UpdateSelectedUi(true);
                        }
                        break;
                    }
                case "log":
                    if (!string.IsNullOrWhiteSpace(ev.Message)) Log(ev.Message);
                    break;
                case "error":
                    {
                        string msg = string.IsNullOrWhiteSpace(ev.Message) ? "Ошибка ядра Relay" : ev.Message;
                        active.Error = Redaction.Clean(msg);
                        active.State = ExitState.Error;
                        _lastErrors[active.ProfileId] = active.Error;
                        LogError("Ошибка профиля «" + active.ProfileName + "»: " + active.Error);
                        UpdateSelectedUi(true);
                        break;
                    }
                case "stopped":
                    active.StoppedEvent = true;
                    break;
                default:
                    if (!string.IsNullOrWhiteSpace(ev.Message)) Log(ev.Message);
                    break;
            }
        }

        private void HandleExit(ActiveExit active, int gen, int code)
        {
            if (active.ExitHandled) return;
            active.ExitHandled = true;
            if (_closing) return;
            if (!ReferenceEquals(_active, active) || active.Generation != gen)
            {
                try { if (active.Session != null) active.Session.Dispose(); } catch { }
                return;
            }
            bool wasStopping = active.StopRequested && string.IsNullOrEmpty(active.Error);
            bool hadError = !string.IsNullOrEmpty(active.Error) || active.State == ExitState.Error;
            if (active.Session != null)
            {
                try { active.Session.Dispose(); } catch { }
            }
            _active = null;
            if (wasStopping && !hadError)
            {
                _lastErrors.Remove(active.ProfileId);
                Log("Профиль «" + active.ProfileName + "» остановлен");
                UpdateSelectedUi(true);
                SetRouteRunning(false);
            }
            else
            {
                string msg = active.Error;
                if (string.IsNullOrWhiteSpace(msg))
                {
                    if (active.State == ExitState.Starting)
                        msg = "Процесс выхода завершился до подтверждения готовности (код " + code + ")";
                    else if (wasStopping)
                        msg = "Процесс выхода завершился при остановке с ошибкой (код " + code + ")";
                    else
                        msg = "Процесс выхода завершился неожиданно (код " + code + ")";
                }
                _lastErrors[active.ProfileId] = msg;
                LogError("Профиль «" + active.ProfileName + "»: " + msg);
                UpdateSelectedUi(true);
                if (active.ProfileId == _selectedId) SetRouteRunning(false);
            }
        }

        private void StopActiveAsync()
        {
            var active = _active;
            if (active == null) return;
            if (active.State == ExitState.Stopping) return;
            active.StopRequested = true;
            active.State = ExitState.Stopping;
            Log("Остановка профиля «" + active.ProfileName + "»…");
            UpdateSelectedUi(false);
            if (active.Session != null)
            {
                var task = RequestStopAsync(active);
                _ = task.ContinueWith(t => { });
            }
        }

        private async Task RequestStopAsync(ActiveExit active)
        {
            var session = active.Session;
            if (session == null) return;
            try { await session.SendStopAsync(); } catch { }
            var wait = session.WaitForExitAsync();
            var finished = await Task.WhenAny(wait, Task.Delay(10000));
            if (finished != wait)
            {
                if (ReferenceEquals(_active, active) && string.IsNullOrEmpty(active.Error))
                {
                    active.Error = "Процесс не остановился за 10 секунд и был завершён принудительно";
                    LogError("Профиль «" + active.ProfileName + "»: " + active.Error);
                }
                try { session.Terminate(); } catch { }
                await Task.WhenAny(wait, Task.Delay(2500));
            }
        }

        private void SetProfileError(string profileId, string message)
        {
            string clean = Redaction.Clean(message);
            _lastErrors[profileId] = clean;
            var p = _store.Data.Profiles.FirstOrDefault(x => x.Id == profileId);
            LogError("Профиль «" + (p != null ? p.Name : profileId) + "»: " + clean);
            UpdateSelectedUi(true);
            if (profileId == _selectedId) SetRouteRunning(false);
        }

        internal async Task TestWaitForStateAsync(string profileId, ExitState state, int timeoutMs)
        {
            var sw = Stopwatch.StartNew();
            while (sw.ElapsedMilliseconds < timeoutMs)
            {
                string err;
                var currentId = _selectedId;
                var current = CurrentSelectedState(out err);
                if (profileId == currentId && current == state) return;
                await Task.Delay(25);
            }
            throw new TimeoutException("Состояние " + state + " не достигнуто за " + timeoutMs + " мс");
        }

        internal int ActiveProcessIdForTest
        {
            get { return _active != null && _active.Session != null ? _active.Session.ProcessId : 0; }
        }

        internal bool HasActiveForTest { get { return _active != null; } }
        internal bool ActiveHasExitedForTest { get { return _active == null || _active.Session == null || _active.Session.HasExited; } }
        internal string SelectedIdForTest { get { return _selectedId; } }
        internal void StartForTest() { var t = OnStartStopClickAsync(); }
        internal void StopForTest() { var t = OnStartStopClickAsync(); }
        internal void SelectForTest(string id) { SelectProfile(id, true); }
        internal void KillActiveForTest()
        {
            if (_active != null && _active.Session != null) _active.Session.Terminate();
        }
        internal bool CopyButtonEnabledForTest { get { return _copyButton.IsEnabled; } }
        internal string CopyTooltipForTest { get { return Convert.ToString(_copyButton.ToolTip) ?? ""; } }
        internal void ClickCopyForTest() { OnCopyClientClick(); }
        internal double CopyConfirmOpacityForTest { get { return _copyConfirm.Opacity; } }
        internal Visibility CopyConfirmVisibilityForTest { get { return _copyConfirm.Visibility; } }
        internal void SeedProfilesForTest(IEnumerable<ProfileRecord> profiles, IEnumerable<ServerRecord> servers)
        {
            foreach (var s in servers) _store.Data.Servers.Add(s);
            foreach (var p in profiles) _store.Data.Profiles.Add(p);
            _store.Save();
            LoadProfilesIntoList(true);
        }
        internal string StatusTextForTest { get { return _statusText != null ? _statusText.Text : ""; } }
        internal string SelectedNameTextForTest { get { return _selectedName != null ? _selectedName.Text : ""; } }
        internal string RouteRoomValueForTest { get { return _routeRoomValue != null ? _routeRoomValue.Text : ""; } }
        internal string RouteEgressValueForTest { get { return _routeEgressValue != null ? _routeEgressValue.Text : ""; } }
        internal string EgressDetailTextForTest { get { return _egressDetail != null ? _egressDetail.Text : ""; } }
        internal double RouteProgressForTest { get { return _routeLine != null && _routeLine.ActualWidth > 0 ? _routeClip.Rect.Width / _routeLine.ActualWidth : _routeProgress; } }
        internal double ExitMarkerOpacityForTest { get { return _exitMarker != null ? _exitMarker.Opacity : 0; } }
        internal double SelectionMarkerYForTest { get { return _selectionTransform != null ? _selectionTransform.Y : 0; } }
        internal IReadOnlyList<string> ProfileNamesForTest { get { return _store.Data.Profiles.Select(p => p.Name).ToList(); } }
        internal IReadOnlyList<RadioButton> ProfileRowsForTest { get { return _profileRows; } }
        internal FrameworkElement FocusedElementForTest { get { return Keyboard.FocusedElement as FrameworkElement; } }
        internal void FocusCreateButtonForTest() { if (_createProfileButton != null) { _createProfileButton.Focus(); Keyboard.Focus(_createProfileButton); } }
        internal void FocusServerButtonForTest() { if (_serverButton != null) { _serverButton.Focus(); Keyboard.Focus(_serverButton); } }
        internal bool IsFocusedInsideModalForTest { get { var f = Keyboard.FocusedElement as DependencyObject; return f != null && _activeModalPanel != null && IsDescendant(_activeModalPanel, f); } }
        internal static bool IsDescendant(DependencyObject ancestor, DependencyObject child)
        {
            var cur = child;
            while (cur != null)
            {
                if (ReferenceEquals(cur, ancestor)) return true;
                cur = VisualTreeHelper.GetParent(cur);
            }
            return false;
        }
        internal string FocusedElementAutomationNameForTest
        {
            get
            {
                var fe = Keyboard.FocusedElement as DependencyObject;
                return fe != null ? (AutomationProperties.GetName(fe) ?? "") : "";
            }
        }
        internal string AccessibilityIssuesForTest()
        {
            var issues = new List<string>();
            WalkVisual(_root, d =>
            {
                var b = d as ButtonBase;
                var tb = d as TextBox;
                if (b != null && b.IsVisible && string.IsNullOrWhiteSpace(AutomationProperties.GetName(b)))
                    issues.Add("Button without name: " + (b.Content as string ?? b.GetType().Name));
                if (tb != null && tb.IsVisible && string.IsNullOrWhiteSpace(AutomationProperties.GetName(tb)))
                    issues.Add("TextBox without name");
            });
            return string.Join("; ", issues);
        }
        private static void WalkVisual(DependencyObject node, Action<DependencyObject> visit)
        {
            if (node == null) return;
            visit(node);
            int n = VisualTreeHelper.GetChildrenCount(node);
            for (int i = 0; i < n; i++) WalkVisual(VisualTreeHelper.GetChild(node, i), visit);
        }
        internal List<string> LayoutOverflowIssuesForTest()
        {
            var issues = new List<string>();
            if (_root == null) return issues;
            var rootRect = new Rect(0, 0, _root.ActualWidth, _root.ActualHeight);
            WalkVisual(_root, d =>
            {
                var fe = d as FrameworkElement;
                if (fe == null || !fe.IsVisible || fe.ActualWidth <= 0 || fe.ActualHeight <= 0) return;
                if (fe is ScrollViewer || fe is System.Windows.Controls.Primitives.ScrollBar) return;
                bool insideScroll = false;
                var p = VisualTreeHelper.GetParent(fe);
                while (p != null) { if (p is ScrollViewer) { insideScroll = true; break; } p = VisualTreeHelper.GetParent(p); }
                if (insideScroll) return;
                if (!IsDescendant(_root, fe)) return;
                try
                {
                    var tr = fe.TransformToAncestor(_root);
                    var r = tr.TransformBounds(new Rect(0, 0, fe.ActualWidth, fe.ActualHeight));
                    if (r.Left < -1.5 || r.Top < -1.5 || r.Right > rootRect.Right + 1.5 || r.Bottom > rootRect.Bottom + 1.5)
                    {
                        string label = fe is TextBlock ? "TextBlock:" + ((TextBlock)fe).Text : fe is Button ? "Button:" + Convert.ToString(((Button)fe).Content) : fe.GetType().Name;
                        var item = label + " bounds=" + string.Format(CultureInfo.InvariantCulture, "{0:F1}", r) + " root=" + rootRect.Width.ToString("F1", CultureInfo.InvariantCulture) + "x" + rootRect.Height.ToString("F1", CultureInfo.InvariantCulture);
                        if (issues.Count < 8 && !issues.Contains(item)) issues.Add(item);
                    }
                }
                catch { }
            });
            return issues;
        }
        internal double ContentWidthForTest { get { return _root != null ? _root.ActualWidth : 0; } }
        internal double ContentHeightForTest { get { return _root != null ? _root.ActualHeight : 0; } }
    }
}
