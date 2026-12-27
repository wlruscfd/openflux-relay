using System;
using System.Collections.Generic;
using System.Globalization;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Automation;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Threading;

namespace OpenFluxRelay
{
    public partial class MainWindow
    {
        internal enum ModalKind { None, ProfileEditor, ServerSetup, Journal, SingBox }

        private Grid _modalLayer;
        private bool _modalVisible;
        private ModalKind _modalKind = ModalKind.None;
        private Border _profileEditorPanel;
        private Border _serverSetupPanel;
        private Border _journalPanel;
        private Border _singBoxPanel;
        private Border _activeModalPanel;
        private TranslateTransform _profileEditorTranslate;
        private TranslateTransform _serverSetupTranslate;
        private TranslateTransform _journalTranslate;
        private TranslateTransform _singBoxTranslate;
        private TranslateTransform _activeModalTranslate;
        private int _modalAnimVersion;
        private IInputElement _modalInvoker;

        // Profile editor controls
        private TextBox _profileNameBox;
        private ComboBox _profileTransportCombo;
        private StackPanel _transportFieldsPanel;
        private TextBlock _urlLabel;
        private TextBox _urlBox;
        private StackPanel _tokenPanel;
        private TextBox _tokenBox;
        private StackPanel _uidPanel;
        private TextBox _uidBox;
        private StackPanel _listenPanel;
        private TextBlock _listenLabel;
        private TextBox _listenBox;
        private StackPanel _keyPanel;
        private TextBox _keyBox;
        private RadioButton _egressPcRadio;
        private RadioButton _egressNaiveRadio;
        private StackPanel _naiveServerPanel;
        private ComboBox _naiveServerCombo;
        private TextBlock _profileValidation;
        private ScrollViewer _profileEditorScroll;

        // Server setup controls
        private TextBox _serverHostBox;
        private TextBox _serverPortBox;
        private TextBox _serverUserBox;
        private Button _serverKeyButton;
        private string _serverKeyPath = "";
        private TextBox _serverDomainBox;
        private TextBlock _serverResultStatus;
        private ScaleTransform _serverResultScale;
        private TextBlock _serverResultSummary;
        private ScrollViewer _serverPlanScroll;
        private StackPanel _serverPlanContent;
        private Button _serverCancelButton;
        private Button _serverCheckButton;
        private Button _serverInstallButton;
        private ProvisionPlan _serverPlan;
        private bool _serverBusy;
        private CancellationTokenSource _serverCts;
        private int _serverOpId;
        private ScrollViewer _serverContentScroll;

        // Journal controls
        private TextBox _journalText;
        private Button _journalCloseButton;

        // sing-box controls
        private TextBlock _singBoxStatusText;
        private TextBlock _singBoxDetailText;
        private TextBlock _singBoxResultText;
        private Button _singBoxInstallButton;
        private Button _singBoxCloseButton;
        private Button _singBoxRefreshButton;
        private bool _singBoxBusy;

        private static TextBlock FormLabel(string text)
        {
            var tb = new TextBlock { Text = text, Style = Theme.Style("FieldLabel") };
            return tb;
        }

        private static TextBox FormField(string name, string text = "")
        {
            var tb = new TextBox { Style = Theme.Style("Field"), Text = text ?? "" };
            AutomationProperties.SetName(tb, name);
            return tb;
        }

        private static Border PanelCard(double width)
        {
            return new Border
            {
                Style = Theme.Style("Card"),
                Width = width,
                HorizontalAlignment = HorizontalAlignment.Center,
                VerticalAlignment = VerticalAlignment.Center,
                Padding = new Thickness(24, 20, 24, 20),
                Visibility = Visibility.Collapsed,
                Opacity = 0
            };
        }

        private Border MakeModalBorder(double width, TranslateTransform translate, string automationName)
        {
            var border = PanelCard(width);
            border.RenderTransform = translate;
            AutomationProperties.SetName(border, automationName);
            KeyboardNavigation.SetTabNavigation(border, KeyboardNavigationMode.Cycle);
            KeyboardNavigation.SetControlTabNavigation(border, KeyboardNavigationMode.Cycle);
            KeyboardNavigation.SetDirectionalNavigation(border, KeyboardNavigationMode.Contained);
            FocusManager.SetIsFocusScope(border, true);
            return border;
        }

        private void BuildModals()
        {
            _modalLayer = new Grid
            {
                Visibility = Visibility.Collapsed,
                Background = Theme.Brush("Overlay"),
                Opacity = 0
            };
            _modalLayer.SizeChanged += (s, e) => UpdateModalMaxHeights();

            BuildProfileEditor();
            BuildServerSetup();
            BuildJournal();
            BuildSingBox();
            _root.Children.Add(_modalLayer);
        }

        private void UpdateModalMaxHeights()
        {
            double maxH = Math.Max(220, (_root != null ? _root.ActualHeight : 520) - 28);
            if (_profileEditorPanel != null) _profileEditorPanel.MaxHeight = maxH;
            if (_serverSetupPanel != null) _serverSetupPanel.MaxHeight = maxH;
            if (_journalPanel != null) _journalPanel.MaxHeight = maxH;
            if (_singBoxPanel != null) _singBoxPanel.MaxHeight = maxH;
            if (_journalText != null) _journalText.MaxHeight = Math.Max(120, maxH - 160);
            if (_serverPlanScroll != null) _serverPlanScroll.MaxHeight = Math.Max(45, Math.Min(120, maxH - 435));
            if (_profileEditorScroll != null) _profileEditorScroll.MaxHeight = Math.Max(120, maxH - 40);
            if (_serverContentScroll != null) _serverContentScroll.MaxHeight = Math.Max(120, maxH - 78);
        }

        private void BuildProfileEditor()
        {
            _profileEditorTranslate = new TranslateTransform(0, 8);
            _profileEditorPanel = MakeModalBorder(510, _profileEditorTranslate, "Создать профиль");
            var outer = new Grid();
            _profileEditorScroll = new ScrollViewer
            {
                VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
                HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
                Focusable = false
            };
            var content = new StackPanel { Margin = new Thickness(0, 0, 4, 0) };
            content.Children.Add(Text("Создать профиль", "Title"));

            content.Children.Add(FormLabel("Имя профиля"));
            _profileNameBox = FormField("Имя профиля", "Рабочий");
            _profileNameBox.Margin = new Thickness(0, 0, 0, 0);
            _profileNameBox.TextChanged += (s, e) => UpdateProfileValidation();
            content.Children.Add(_profileNameBox);

            content.Children.Add(FormLabel("Транспорт"));
            _profileTransportCombo = new ComboBox { Style = Theme.Style("FieldCombo") };
            AutomationProperties.SetName(_profileTransportCombo, "Транспорт");
            foreach (var t in TransportCatalog.All)
            {
                var item = new ComboBoxItem { Content = t.Label, Tag = t.Key };
                _profileTransportCombo.Items.Add(item);
            }
            _profileTransportCombo.SelectedIndex = 0;
            _profileTransportCombo.SelectionChanged += (s, e) => { UpdateTransportFields(); UpdateProfileValidation(); };
            content.Children.Add(_profileTransportCombo);

            _transportFieldsPanel = new StackPanel();
            _urlLabel = FormLabel("Ссылка на комнату");
            _transportFieldsPanel.Children.Add(_urlLabel);
            _urlBox = FormField("Ссылка", "");
            _urlBox.TextChanged += (s, e) => UpdateProfileValidation();
            _transportFieldsPanel.Children.Add(_urlBox);

            _tokenPanel = new StackPanel();
            _tokenPanel.Children.Add(FormLabel("Токен MAX"));
            _tokenBox = FormField("Токен MAX", "");
            _tokenBox.TextChanged += (s, e) => UpdateProfileValidation();
            _tokenPanel.Children.Add(_tokenBox);
            _transportFieldsPanel.Children.Add(_tokenPanel);

            _uidPanel = new StackPanel();
            _uidPanel.Children.Add(FormLabel("UID"));
            _uidBox = FormField("UID", "");
            _uidBox.TextChanged += (s, e) => UpdateProfileValidation();
            _uidPanel.Children.Add(_uidBox);
            _transportFieldsPanel.Children.Add(_uidPanel);

            _listenPanel = new StackPanel();
            _listenLabel = FormLabel("Адрес прослушивания (host:port)");
            _listenPanel.Children.Add(_listenLabel);
            _listenBox = FormField("Адрес прослушивания", "");
            _listenBox.TextChanged += (s, e) => UpdateProfileValidation();
            _listenPanel.Children.Add(_listenBox);
            _transportFieldsPanel.Children.Add(_listenPanel);

            _keyPanel = new StackPanel();
            _keyPanel.Children.Add(FormLabel("Ключ"));
            _keyBox = FormField("Ключ", "");
            _keyBox.TextChanged += (s, e) => UpdateProfileValidation();
            _keyPanel.Children.Add(_keyBox);
            _transportFieldsPanel.Children.Add(_keyPanel);
            content.Children.Add(_transportFieldsPanel);

            content.Children.Add(FormLabel("Выход в интернет"));
            var egressBorder = new Border
            {
                Background = Theme.Brush("Soft"),
                BorderBrush = Theme.Brush("SoftLine"),
                BorderThickness = new Thickness(1),
                CornerRadius = new CornerRadius(6),
                Padding = new Thickness(10, 7, 10, 7)
            };
            var egressStack = new StackPanel { Orientation = Orientation.Horizontal };
            _egressPcRadio = new RadioButton
            {
                IsChecked = true,
                GroupName = "Egress",
                Content = "Через этот ПК",
                VerticalContentAlignment = VerticalAlignment.Center,
                Foreground = Theme.Brush("Ink")
            };
            AutomationProperties.SetName(_egressPcRadio, "Через этот ПК");
            _egressPcRadio.Checked += (s, e) => UpdateEgressFields();
            egressStack.Children.Add(_egressPcRadio);
            _egressNaiveRadio = new RadioButton
            {
                GroupName = "Egress",
                Content = "Свой сервер Naive+QUIC",
                Margin = new Thickness(18, 0, 0, 0),
                VerticalContentAlignment = VerticalAlignment.Center,
                Foreground = Theme.Brush("Ink")
            };
            AutomationProperties.SetName(_egressNaiveRadio, "Свой сервер Naive+QUIC");
            _egressNaiveRadio.Checked += (s, e) => UpdateEgressFields();
            _egressNaiveRadio.Unchecked += (s, e) => UpdateEgressFields();
            egressStack.Children.Add(_egressNaiveRadio);
            egressBorder.Child = egressStack;
            content.Children.Add(egressBorder);

            _naiveServerPanel = new StackPanel { Visibility = Visibility.Collapsed };
            _naiveServerPanel.Children.Add(FormLabel("Сервер Naive+QUIC"));
            _naiveServerCombo = new ComboBox { Style = Theme.Style("FieldCombo") };
            AutomationProperties.SetName(_naiveServerCombo, "Сервер Naive+QUIC");
            _naiveServerCombo.SelectionChanged += (s, e) => UpdateProfileValidation();
            _naiveServerPanel.Children.Add(_naiveServerCombo);
            var singNote = new TextBlock
            {
                Text = "sing-box загружается отдельно: ссылка «sing-box» внизу окна.",
                Foreground = Theme.Brush("Muted"),
                FontSize = 12,
                Margin = new Thickness(0, 5, 0, 0),
                TextWrapping = TextWrapping.Wrap
            };
            _naiveServerPanel.Children.Add(singNote);
            content.Children.Add(_naiveServerPanel);

            _profileValidation = new TextBlock
            {
                Foreground = Theme.Brush("DangerInk"),
                FontSize = 12,
                TextWrapping = TextWrapping.Wrap,
                Margin = new Thickness(0, 8, 0, 0),
                Visibility = Visibility.Collapsed
            };
            content.Children.Add(_profileValidation);

            var buttons = new StackPanel { Orientation = Orientation.Horizontal, HorizontalAlignment = HorizontalAlignment.Right, Margin = new Thickness(0, 18, 0, 0) };
            var cancel = new Button { Content = "Отмена", Style = Theme.Style("Action"), Margin = new Thickness(0, 0, 8, 0) };
            AutomationProperties.SetName(cancel, "Отмена");
            cancel.Click += (s, e) => CloseModal();
            buttons.Children.Add(cancel);
            var save = new Button { Content = "Сохранить профиль", Style = Theme.Style("Primary") };
            AutomationProperties.SetName(save, "Сохранить профиль");
            save.Click += (s, e) => SaveProfileFromEditor();
            _profileSaveButton = save;
            buttons.Children.Add(save);
            content.Children.Add(buttons);

            _profileEditorScroll.Content = content;
            outer.Children.Add(_profileEditorScroll);
            _profileEditorPanel.Child = outer;
            _modalLayer.Children.Add(_profileEditorPanel);
        }

        private Button _profileSaveButton;

        private void UpdateTransportFields()
        {
            var item = _profileTransportCombo.SelectedItem as ComboBoxItem;
            var key = item != null ? (string)item.Tag : "dion";
            var info = TransportCatalog.Find(key);
            _urlLabel.Text = info.UrlLabel;
            AutomationProperties.SetName(_urlBox, info.UrlLabel);
            _urlBox.AcceptsReturn = info.IsList;
            _urlBox.TextWrapping = info.IsList ? TextWrapping.Wrap : TextWrapping.NoWrap;
            _urlBox.Height = info.IsList ? 74 : double.NaN;
            _urlBox.MinHeight = 35;
            _urlBox.VerticalContentAlignment = info.IsList ? VerticalAlignment.Top : VerticalAlignment.Center;
            _urlBox.ToolTip = info.UrlPlaceholder;
            _urlLabel.Visibility = Visibility.Visible;
            _urlBox.Visibility = Visibility.Visible;
            _tokenPanel.Visibility = info.NeedsToken ? Visibility.Visible : Visibility.Collapsed;
            _uidPanel.Visibility = info.NeedsUid ? Visibility.Visible : Visibility.Collapsed;
            _listenPanel.Visibility = info.NeedsListen ? Visibility.Visible : Visibility.Collapsed;
            _listenLabel.Text = info.Key == "direct" ? "Адрес прослушивания (host:port)" : "Адрес прослушивания (listen)";
            _keyPanel.Visibility = info.NeedsKey ? Visibility.Visible : Visibility.Collapsed;
        }

        private void UpdateEgressFields()
        {
            bool naive = _egressNaiveRadio != null && _egressNaiveRadio.IsChecked == true;
            if (_naiveServerPanel != null) _naiveServerPanel.Visibility = naive ? Visibility.Visible : Visibility.Collapsed;
            UpdateProfileValidation();
            Dispatcher.BeginInvoke(new Action(() => UpdateModalMaxHeights()), DispatcherPriority.Loaded);
        }

        private void RefreshNaiveServerCombo()
        {
            var selectedId = _naiveServerCombo.SelectedItem is ComboBoxItem ? (_naiveServerCombo.SelectedItem as ComboBoxItem).Tag as string : null;
            _naiveServerCombo.Items.Clear();
            if (_store.Data.Servers.Count == 0)
            {
                _naiveServerCombo.Items.Add(new ComboBoxItem { Content = "Сервер не настроен", Tag = "", IsEnabled = false });
                _naiveServerCombo.SelectedIndex = 0;
                _naiveServerCombo.IsEnabled = false;
                return;
            }
            _naiveServerCombo.IsEnabled = true;
            int selectIndex = 0;
            foreach (var s in _store.Data.Servers)
            {
                var item = new ComboBoxItem { Content = s.Domain + (string.IsNullOrEmpty(s.CaddyMode) || s.CaddyMode == "clean" ? "" : " · Caddy"), Tag = s.Id };
                _naiveServerCombo.Items.Add(item);
                if (s.Id == selectedId) selectIndex = _naiveServerCombo.Items.Count - 1;
            }
            _naiveServerCombo.SelectedIndex = selectIndex;
        }

        private string SelectedTransportKey()
        {
            var item = _profileTransportCombo.SelectedItem as ComboBoxItem;
            return item != null ? (string)item.Tag : "dion";
        }

        private string SelectedNaiveServerId()
        {
            var item = _naiveServerCombo.SelectedItem as ComboBoxItem;
            if (item == null) return null;
            var id = item.Tag as string;
            if (string.IsNullOrWhiteSpace(id)) return null;
            return _store.FindServer(id) != null ? id : null;
        }

        private ProfileRecord DraftProfile()
        {
            var p = new ProfileRecord
            {
                Id = Guid.NewGuid().ToString("N"),
                Name = (_profileNameBox.Text ?? "").Trim(),
                Transport = SelectedTransportKey(),
                Url = (_urlBox.Text ?? "").Trim(),
                Token = (_tokenBox.Text ?? "").Trim(),
                Uid = (_uidBox.Text ?? "").Trim(),
                Listen = (_listenBox.Text ?? "").Trim(),
                KeyToken = (_keyBox.Text ?? "").Trim(),
                Egress = _egressNaiveRadio.IsChecked == true ? "naive" : "pc",
                ServerId = _egressNaiveRadio.IsChecked == true ? SelectedNaiveServerId() : null
            };
            var info = TransportCatalog.Find(p.Transport);
            if (info.IsList)
            {
                p.DocUrls = (p.Url ?? "").Split(new[] { '\r', '\n' }, StringSplitOptions.RemoveEmptyEntries).Select(x => x.Trim()).Where(x => x.Length > 0).ToList();
            }
            return p;
        }

        private void UpdateProfileValidation()
        {
            if (_profileValidation == null || _profileSaveButton == null) return;
            var draft = DraftProfile();
            string error = TransportCatalog.ValidateDraft(draft, _store.Data.Profiles);
            if (error == null && draft.Egress == "naive" && draft.ServerId == null)
                error = "Выберите настроенный сервер Naive+QUIC или настройте сервер";
            if (error != null)
            {
                _profileValidation.Text = error;
                _profileValidation.Visibility = Visibility.Visible;
                _profileSaveButton.IsEnabled = false;
            }
            else
            {
                _profileValidation.Visibility = Visibility.Collapsed;
                _profileSaveButton.IsEnabled = true;
            }
        }

        private void ResetProfileEditor()
        {
            _profileNameBox.Text = "Рабочий";
            _profileTransportCombo.SelectedIndex = 0;
            _urlBox.Text = "";
            _tokenBox.Text = "";
            _uidBox.Text = "";
            _listenBox.Text = "";
            _keyBox.Text = "";
            _egressPcRadio.IsChecked = true;
            RefreshNaiveServerCombo();
            UpdateTransportFields();
            UpdateEgressFields();
            UpdateProfileValidation();
            _profileValidation.Visibility = Visibility.Collapsed;
        }

        private IInputElement SafeModalInvoker(IInputElement fallback)
        {
            var focused = Keyboard.FocusedElement as IInputElement;
            var focusedDep = focused as DependencyObject;
            if (focused != null && focusedDep != null)
            {
                if (IsDescendant(_modalLayer, focusedDep)) return fallback;
                var fe = focused as FrameworkElement;
                if (fe != null && (!fe.IsVisible || !fe.IsEnabled)) return fallback;
                return focused;
            }
            return fallback;
        }

        private void OpenProfileEditor()
        {
            _modalInvoker = SafeModalInvoker(_createProfileButton);
            ResetProfileEditor();
            OpenModal(ModalKind.ProfileEditor, _profileEditorPanel, _profileEditorTranslate, () =>
            {
                _profileNameBox.Focus();
                _profileNameBox.SelectAll();
            });
        }

        private void SaveProfileFromEditor()
        {
            var draft = DraftProfile();
            string error = TransportCatalog.ValidateDraft(draft, _store.Data.Profiles);
            if (error == null && draft.Egress == "naive" && draft.ServerId == null)
                error = "Выберите настроенный сервер Naive+QUIC или настройте сервер";
            if (error != null)
            {
                _profileValidation.Text = error;
                _profileValidation.Visibility = Visibility.Visible;
                _profileSaveButton.IsEnabled = false;
                return;
            }
            _store.AddOrUpdateProfile(draft);
            Log("Профиль сохранён: «" + draft.Name + "» (" + TransportCatalog.LabelFor(draft.Transport) + ", " + (draft.Egress == "naive" ? "свой сервер Naive+QUIC" : "через этот ПК") + ")");
            CloseModal();
            LoadProfilesIntoList(true);
        }

        private void BuildServerSetup()
        {
            _serverSetupTranslate = new TranslateTransform(0, 8);
            _serverSetupPanel = MakeModalBorder(510, _serverSetupTranslate, "Настроить сервер");
            _serverSetupPanel.Padding = new Thickness(24, 12, 24, 12);
            var outer = new Grid();
            outer.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
            outer.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            _serverContentScroll = new ScrollViewer
            {
                VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
                HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
                Focusable = false
            };
            var content = new StackPanel { Margin = new Thickness(0, 0, 4, 0) };
            content.Children.Add(Text("Настроить сервер", "Title"));
            var sub = new TextBlock { Text = "Naive+QUIC на своём сервере", Foreground = Theme.Brush("Muted"), Margin = new Thickness(0, 3, 0, 1) };
            content.Children.Add(sub);

            var row1 = new Grid();
            row1.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            row1.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(12) });
            row1.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(88) });
            var hostPanel = new StackPanel();
            var hostLabel = FormLabel("SSH-хост"); hostLabel.Margin = new Thickness(0, 5, 0, 3);
            hostPanel.Children.Add(hostLabel);
            _serverHostBox = FormField("SSH-хост");
            _serverHostBox.TextChanged += (s, e) => InvalidateServerPlan();
            hostPanel.Children.Add(_serverHostBox);
            row1.Children.Add(hostPanel);
            var portPanel = new StackPanel();
            Grid.SetColumn(portPanel, 2);
            var portLabel = FormLabel("Порт SSH"); portLabel.Margin = new Thickness(0, 5, 0, 3);
            portPanel.Children.Add(portLabel);
            _serverPortBox = FormField("Порт SSH", "22");
            _serverPortBox.TextChanged += (s, e) => InvalidateServerPlan();
            portPanel.Children.Add(_serverPortBox);
            row1.Children.Add(portPanel);
            content.Children.Add(row1);

            var row2 = new Grid();
            row2.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(128) });
            row2.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(12) });
            row2.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            var userPanel = new StackPanel();
            var userLabel = FormLabel("Пользователь SSH"); userLabel.Margin = new Thickness(0, 5, 0, 3);
            userPanel.Children.Add(userLabel);
            _serverUserBox = FormField("Пользователь SSH", "root");
            _serverUserBox.TextChanged += (s, e) => InvalidateServerPlan();
            userPanel.Children.Add(_serverUserBox);
            row2.Children.Add(userPanel);
            var keyPanel = new StackPanel();
            Grid.SetColumn(keyPanel, 2);
            var keyLabel = FormLabel("Ключ SSH"); keyLabel.Margin = new Thickness(0, 5, 0, 3);
            keyPanel.Children.Add(keyLabel);
            _serverKeyButton = new Button
            {
                Content = "Выбрать файл…",
                Style = Theme.Style("Action"),
                Height = 35,
                HorizontalContentAlignment = HorizontalAlignment.Left,
                Padding = new Thickness(10, 0, 10, 0)
            };
            AutomationProperties.SetName(_serverKeyButton, "Ключ SSH — выбрать файл");
            _serverKeyButton.Click += (s, e) => PickServerKeyFile();
            keyPanel.Children.Add(_serverKeyButton);
            row2.Children.Add(keyPanel);
            content.Children.Add(row2);

            var domainLabel = FormLabel("Домен"); domainLabel.Margin = new Thickness(0, 5, 0, 3);
            content.Children.Add(domainLabel);
            _serverDomainBox = FormField("Домен");
            _serverDomainBox.TextChanged += (s, e) => InvalidateServerPlan();
            content.Children.Add(_serverDomainBox);

            var divider = new Border
            {
                BorderBrush = Theme.Brush("Line"),
                BorderThickness = new Thickness(0, 1, 0, 0),
                Margin = new Thickness(0, 6, 0, 0),
                Padding = new Thickness(0, 6, 0, 0)
            };
            var checkBlock = new StackPanel();
            checkBlock.Children.Add(Text("Проверка перед установкой", "Section"));
            checkBlock.Children.Add(new TextBlock { Text = "SSH-доступ, DNS и работа TCP/UDP 443", Foreground = Theme.Brush("Muted"), Margin = new Thickness(0, 4, 0, 0) });
            _serverResultStatus = new TextBlock
            {
                Text = "",
                FontWeight = FontWeights.SemiBold,
                Foreground = Theme.Brush("Emerald"),
                Margin = new Thickness(0, 6, 0, 0),
                Opacity = 0,
                RenderTransformOrigin = new Point(0, 0.5),
                TextWrapping = TextWrapping.Wrap
            };
            AutomationProperties.SetLiveSetting(_serverResultStatus, AutomationLiveSetting.Polite);
            _serverResultScale = new ScaleTransform(0.96, 0.96);
            _serverResultStatus.RenderTransform = _serverResultScale;
            checkBlock.Children.Add(_serverResultStatus);
            _serverResultSummary = new TextBlock
            {
                Foreground = Theme.Brush("Muted"),
                Margin = new Thickness(0, 4, 0, 0),
                TextWrapping = TextWrapping.Wrap,
                FontSize = 13
            };
            checkBlock.Children.Add(_serverResultSummary);
            _serverPlanScroll = new ScrollViewer
            {
                VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
                HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
                Margin = new Thickness(0, 6, 0, 0),
                Visibility = Visibility.Collapsed,
                Focusable = false,
                MaxHeight = 90
            };
            _serverPlanContent = new StackPanel();
            _serverPlanScroll.Content = _serverPlanContent;
            checkBlock.Children.Add(_serverPlanScroll);
            divider.Child = checkBlock;
            content.Children.Add(divider);

            var buttons = new StackPanel { Orientation = Orientation.Horizontal, HorizontalAlignment = HorizontalAlignment.Right, Margin = new Thickness(0, 10, 0, 0) };
            _serverCancelButton = new Button { Content = "Отмена", Style = Theme.Style("Action"), Margin = new Thickness(0, 0, 8, 0) };
            AutomationProperties.SetName(_serverCancelButton, "Отмена настройки сервера");
            _serverCancelButton.Click += (s, e) => CloseModal();
            buttons.Children.Add(_serverCancelButton);
            _serverCheckButton = new Button { Content = "Проверить", Style = Theme.Style("Primary"), Margin = new Thickness(0, 0, 8, 0) };
            AutomationProperties.SetName(_serverCheckButton, "Проверить сервер");
            _serverCheckButton.Click += async (s, e) => await RunServerPlanAsync();
            buttons.Children.Add(_serverCheckButton);
            _serverInstallButton = new Button { Content = "Установить", Style = Theme.Style("Action"), IsEnabled = false, Opacity = 1 };
            AutomationProperties.SetName(_serverInstallButton, "Установить на сервер");
            _serverInstallButton.Click += async (s, e) => await RunServerApplyAsync();
            buttons.Children.Add(_serverInstallButton);
            Grid.SetRow(buttons, 1);
            outer.Children.Add(buttons);

            _serverContentScroll.Content = content;
            Grid.SetRow(_serverContentScroll, 0);
            outer.Children.Add(_serverContentScroll);
            _serverSetupPanel.Child = outer;
            _modalLayer.Children.Add(_serverSetupPanel);
        }

        private void PickServerKeyFile()
        {
            var dlg = new Microsoft.Win32.OpenFileDialog
            {
                Title = "Ключ SSH",
                CheckFileExists = true,
                Multiselect = false,
                Filter = "Ключи и все файлы|*.*"
            };
            var home = Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
            var sshDir = System.IO.Path.Combine(home, ".ssh");
            if (System.IO.Directory.Exists(sshDir)) dlg.InitialDirectory = sshDir;
            if (dlg.ShowDialog(this) == true)
            {
                _serverKeyPath = dlg.FileName;
                _serverKeyButton.Content = System.IO.Path.GetFileName(dlg.FileName);
                _serverKeyButton.ToolTip = dlg.FileName;
                InvalidateServerPlan();
            }
        }

        private bool ValidateServerForm(out string error)
        {
            error = null;
            if (string.IsNullOrWhiteSpace(_serverHostBox.Text)) { error = "Укажите SSH-хост"; return false; }
            if (string.IsNullOrWhiteSpace(_serverDomainBox.Text)) { error = "Укажите домен"; return false; }
            if (string.IsNullOrWhiteSpace(_serverUserBox.Text)) { error = "Укажите пользователя SSH"; return false; }
            int port;
            if (!int.TryParse((_serverPortBox.Text ?? "").Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out port) || port < 1 || port > 65535)
            {
                error = "Порт SSH должен быть числом 1–65535";
                return false;
            }
            return true;
        }

        private void OpenServerSetup()
        {
            _modalInvoker = SafeModalInvoker(_serverButton);
            OpenModal(ModalKind.ServerSetup, _serverSetupPanel, _serverSetupTranslate, () =>
            {
                if (string.IsNullOrWhiteSpace(_serverHostBox.Text)) _serverHostBox.Focus(); else _serverDomainBox.Focus();
            });
        }

        private void InvalidateServerPlan()
        {
            if (!_serverBusy)
            {
                if (_serverPlan == null && !_serverInstallButton.IsEnabled) return;
                _serverPlan = null;
                _serverInstallButton.IsEnabled = false;
                if (_serverPlanScroll != null) _serverPlanScroll.Visibility = Visibility.Collapsed;
                if (_serverPlanContent != null) _serverPlanContent.Children.Clear();
                _serverResultStatus.Text = "Поля изменены — выполните проверку снова";
                _serverResultStatus.Foreground = Theme.Brush("Muted");
                _serverResultStatus.Opacity = 1;
                _serverResultScale.ScaleX = 1;
                _serverResultScale.ScaleY = 1;
                if (_serverResultSummary != null) _serverResultSummary.Text = "";
            }
        }

        private void HideServerResultForPending()
        {
            _serverResultStatus.Text = "";
            _serverResultStatus.Opacity = 0;
            _serverResultScale.ScaleX = 0.96;
            _serverResultScale.ScaleY = 0.96;
        }

        private void ShowServerResult(string text, Brush brush)
        {
            _serverResultStatus.Text = text;
            _serverResultStatus.Foreground = brush;
            MotionFx.AnimateDouble(_serverResultStatus, UIElement.OpacityProperty, 1, MotionSpec.CheckResultMs, MotionCurve.EaseOut, Motion, "check-result-opacity", null);
            MotionFx.AnimateDouble(_serverResultScale, ScaleTransform.ScaleXProperty, 1, MotionSpec.CheckResultMs, MotionCurve.EaseOut, Motion, "check-result-scale", null);
            MotionFx.AnimateDouble(_serverResultScale, ScaleTransform.ScaleYProperty, 1, MotionSpec.CheckResultMs, MotionCurve.EaseOut, Motion, "check-result-scale", null);
        }

        private void SetServerBusy(bool busy, string busyText)
        {
            _serverBusy = busy;
            _serverCheckButton.IsEnabled = !busy;
            _serverCheckButton.Content = busy && busyText == "plan" ? "Проверка…" : "Проверить";
            _serverInstallButton.IsEnabled = !busy && _serverPlan != null && _serverPlan.Ready;
            _serverCancelButton.Content = busy ? "Отмена" : "Отмена";
        }

        private void RenderPlan(ProvisionPlan plan, string error)
        {
            _serverPlanContent.Children.Clear();
            _serverPlanScroll.Visibility = Visibility.Visible;
            if (plan == null)
            {
                if (!string.IsNullOrWhiteSpace(error))
                    _serverPlanContent.Children.Add(new TextBlock { Text = error, Foreground = Theme.Brush("DangerInk"), TextWrapping = TextWrapping.Wrap, FontSize = 13 });
                return;
            }
            if (!string.IsNullOrWhiteSpace(plan.CaddyMode))
            {
                string caddy = "Caddy: " + plan.CaddyMode;
                if (!string.IsNullOrWhiteSpace(plan.CaddyVersion)) caddy += " " + plan.CaddyVersion;
                if (plan.CaddyMode == "existing")
                {
                    caddy += " · forward_proxy: " + (plan.CaddyForwardProxy ? "да" : "нет") + " · HTTP/3: " + (plan.CaddyHTTP3 ? "да" : "нет");
                }
                _serverPlanContent.Children.Add(new TextBlock { Text = caddy, FontWeight = FontWeights.SemiBold, TextWrapping = TextWrapping.Wrap, FontSize = 13, Margin = new Thickness(0, 0, 0, 4) });
            }
            foreach (var ch in plan.Checks)
            {
                var line = new TextBlock
                {
                    Text = (ch.OK ? "✓ " : "✗ ") + ch.Name + (string.IsNullOrWhiteSpace(ch.Detail) ? "" : ": " + ch.Detail),
                    Foreground = ch.OK ? Theme.Brush("Emerald") : Theme.Brush("DangerInk"),
                    TextWrapping = TextWrapping.Wrap,
                    FontSize = 13,
                    Margin = new Thickness(0, 0, 0, 3)
                };
                _serverPlanContent.Children.Add(line);
            }
            foreach (var cf in plan.Conflicts)
            {
                string line = "Конфликт: " + cf.Protocol + " " + cf.Address;
                if (!string.IsNullOrWhiteSpace(cf.Process)) line += " " + cf.Process;
                if (!string.IsNullOrWhiteSpace(cf.Detail)) line += " (" + cf.Detail + ")";
                _serverPlanContent.Children.Add(new TextBlock { Text = line, Foreground = Theme.Brush("DangerInk"), TextWrapping = TextWrapping.Wrap, FontSize = 13, Margin = new Thickness(0, 0, 0, 3) });
            }
            foreach (var d in plan.Diagnostics)
            {
                if (string.IsNullOrWhiteSpace(d)) continue;
                _serverPlanContent.Children.Add(new TextBlock { Text = "Диагностика: " + d, Foreground = Theme.Brush("DangerInk"), TextWrapping = TextWrapping.Wrap, FontSize = 13, Margin = new Thickness(0, 0, 0, 3) });
            }
            if (plan.Steps.Count > 0)
            {
                _serverPlanContent.Children.Add(new TextBlock { Text = "План:", FontWeight = FontWeights.SemiBold, FontSize = 13, Margin = new Thickness(0, 5, 0, 3) });
                int n = 1;
                foreach (var step in plan.Steps)
                {
                    _serverPlanContent.Children.Add(new TextBlock { Text = n.ToString(CultureInfo.InvariantCulture) + ". " + step, Foreground = Theme.Brush("Muted"), TextWrapping = TextWrapping.Wrap, FontSize = 12, Margin = new Thickness(0, 0, 0, 2) });
                    n++;
                }
            }
            if (!string.IsNullOrWhiteSpace(error))
            {
                _serverPlanContent.Children.Add(new TextBlock { Text = error, Foreground = Theme.Brush("DangerInk"), TextWrapping = TextWrapping.Wrap, FontSize = 13, Margin = new Thickness(0, 5, 0, 0) });
            }
        }

        private void RenderApply(ProvisionApply apply, string error)
        {
            _serverPlanContent.Children.Clear();
            _serverPlanScroll.Visibility = Visibility.Visible;
            if (apply == null)
            {
                if (!string.IsNullOrWhiteSpace(error))
                    _serverPlanContent.Children.Add(new TextBlock { Text = error, Foreground = Theme.Brush("DangerInk"), TextWrapping = TextWrapping.Wrap, FontSize = 13 });
                return;
            }
            if (!string.IsNullOrWhiteSpace(apply.Message))
                _serverPlanContent.Children.Add(new TextBlock { Text = apply.Message, TextWrapping = TextWrapping.Wrap, FontSize = 13, Margin = new Thickness(0, 0, 0, 4) });
            if (!string.IsNullOrWhiteSpace(apply.SiteURL))
                _serverPlanContent.Children.Add(new TextBlock { Text = "Сайт: " + apply.SiteURL, TextWrapping = TextWrapping.Wrap, FontSize = 13, Margin = new Thickness(0, 0, 0, 4) });
            if (!string.IsNullOrWhiteSpace(apply.BackupDir))
                _serverPlanContent.Children.Add(new TextBlock { Text = "Резервная копия: " + apply.BackupDir, Foreground = Theme.Brush("Muted"), TextWrapping = TextWrapping.Wrap, FontSize = 12, Margin = new Thickness(0, 0, 0, 4) });
            foreach (var ch in apply.Checks)
            {
                var line = new TextBlock
                {
                    Text = (ch.OK ? "✓ " : "✗ ") + ch.Name + (string.IsNullOrWhiteSpace(ch.Detail) ? "" : ": " + ch.Detail),
                    Foreground = ch.OK ? Theme.Brush("Emerald") : Theme.Brush("DangerInk"),
                    TextWrapping = TextWrapping.Wrap,
                    FontSize = 13,
                    Margin = new Thickness(0, 0, 0, 3)
                };
                _serverPlanContent.Children.Add(line);
            }
            if (!string.IsNullOrWhiteSpace(error))
            {
                _serverPlanContent.Children.Add(new TextBlock { Text = error, Foreground = Theme.Brush("DangerInk"), TextWrapping = TextWrapping.Wrap, FontSize = 13, Margin = new Thickness(0, 4, 0, 0) });
            }
        }

        private async Task RunServerPlanAsync()
        {
            if (_serverBusy) return;
            string error;
            if (!ValidateServerForm(out error))
            {
                HideServerResultForPending();
                _serverResultSummary.Text = "";
                ShowServerResult(error, Theme.Brush("DangerInk"));
                return;
            }
            if (_serverCts != null) { try { _serverCts.Cancel(); } catch { } _serverCts.Dispose(); }
            _serverCts = new CancellationTokenSource();
            int op = ++_serverOpId;
            var form = new ServerForm
            {
                Host = (_serverHostBox.Text ?? "").Trim(),
                Port = (_serverPortBox.Text ?? "").Trim(),
                User = (_serverUserBox.Text ?? "").Trim(),
                KeyPath = _serverKeyPath,
                Domain = (_serverDomainBox.Text ?? "").Trim().ToLowerInvariant()
            };
            _serverPlan = null;
            _serverInstallButton.IsEnabled = false;
            SetServerBusy(true, "plan");
            HideServerResultForPending();
            _serverResultSummary.Text = "Проверка выполняется…";
            if (_serverPlanScroll != null) _serverPlanScroll.Visibility = Visibility.Collapsed;
            Log("Проверка сервера " + form.Domain + " (SSH " + form.User + "@" + form.Host + ":" + form.Port + ")");
            ProvisionRunResult res = null;
            try
            {
                res = await _backend.ProvisionPlanAsync(form, _serverCts.Token);
            }
            catch (Exception ex)
            {
                res = new ProvisionRunResult { Error = Redaction.Clean(ex.Message) };
            }
            if (!ModalIsOpen(op) || _modalKind != ModalKind.ServerSetup) return;
            SetServerBusy(false, "plan");
            if (res == null) res = new ProvisionRunResult { Error = "Пустой ответ проверки" };
            _serverPlan = res.Plan;
            if (_serverPlan != null)
            {
                if (_serverPlan.Ready)
                {
                    _serverResultSummary.Text = "Caddy: " + (_serverPlan.CaddyMode == "existing" ? "существующий" : "отдельный") + (string.IsNullOrWhiteSpace(_serverPlan.CaddyVersion) ? "" : " " + _serverPlan.CaddyVersion);
                    ShowServerResult("Проверка пройдена: можно устанавливать", Theme.Brush("Emerald"));
                    Log("Проверка сервера пройдена: " + form.Domain + ", режим Caddy " + _serverPlan.CaddyMode);
                }
                else
                {
                    _serverResultSummary.Text = "Есть проблемы — установка недоступна";
                    ShowServerResult("Проверка выявила проблемы", Theme.Brush("DangerInk"));
                    LogError("Проверка сервера: " + form.Domain + ": " + (res.Error ?? "not ready"));
                }
                RenderPlan(_serverPlan, res.Error);
                _serverInstallButton.IsEnabled = _serverPlan.Ready && !_serverBusy;
            }
            else
            {
                _serverResultSummary.Text = "";
                ShowServerResult("Ошибка проверки", Theme.Brush("DangerInk"));
                RenderPlan(null, res.Error ?? "Не удалось выполнить проверку");
                _serverInstallButton.IsEnabled = false;
                if (!string.IsNullOrWhiteSpace(res.Error)) LogError("Ошибка проверки сервера: " + res.Error);
            }
        }

        private async Task RunServerApplyAsync()
        {
            if (_serverBusy) return;
            if (_serverPlan == null || !_serverPlan.Ready)
            {
                ShowServerResult("Сначала выполните проверку", Theme.Brush("DangerInk"));
                return;
            }
            string error;
            if (!ValidateServerForm(out error))
            {
                ShowServerResult(error, Theme.Brush("DangerInk"));
                return;
            }
            _serverCts = new CancellationTokenSource();
            int op = ++_serverOpId;
            var form = new ServerForm
            {
                Host = (_serverHostBox.Text ?? "").Trim(),
                Port = (_serverPortBox.Text ?? "").Trim(),
                User = (_serverUserBox.Text ?? "").Trim(),
                KeyPath = _serverKeyPath,
                Domain = (_serverDomainBox.Text ?? "").Trim().ToLowerInvariant()
            };
            SetServerBusy(true, "apply");
            _serverInstallButton.IsEnabled = false;
            HideServerResultForPending();
            _serverResultSummary.Text = "Установка выполняется…";
            if (_serverPlanScroll != null) _serverPlanScroll.Visibility = Visibility.Collapsed;
            Log("Установка на сервер " + form.Domain + " (SSH " + form.User + "@" + form.Host + ":" + form.Port + ")");
            ProvisionRunResult res = null;
            try
            {
                res = await _backend.ProvisionApplyAsync(form, _serverCts.Token);
            }
            catch (Exception ex)
            {
                res = new ProvisionRunResult { Error = Redaction.Clean(ex.Message) };
            }
            if (!ModalIsOpen(op) || _modalKind != ModalKind.ServerSetup) return;
            SetServerBusy(false, "apply");
            if (res == null) res = new ProvisionRunResult { Error = "Пустой ответ установки" };
            if (res.Apply != null && res.Apply.OK && !string.IsNullOrWhiteSpace(res.Apply.NaiveUri))
            {
                var saved = _store.AddOrUpdateServer(form.Domain, form.Host, res.Apply.NaiveUri, res.Apply.SiteURL, _serverPlan != null ? _serverPlan.CaddyMode : res.Apply.Plan != null ? res.Apply.Plan.CaddyMode : "");
                HideServerResultForPending();
                _serverResultSummary.Text = "Доступ к серверу сохранён в защищённом локальном хранилище";
                ShowServerResult("Сервер настроен: " + form.Domain, Theme.Brush("Emerald"));
                RenderApply(res.Apply, null);
                Log("Сервер настроен и добавлен в список: " + form.Domain);
                _serverPlan = null;
                _serverInstallButton.IsEnabled = false;
                RefreshNaiveServerCombo();
            }
            else if (res.Plan != null)
            {
                _serverPlan = res.Plan;
                HideServerResultForPending();
                _serverResultSummary.Text = "Предварительная проверка не пройдена";
                ShowServerResult("Проверка не пройдена — установка не выполнялась", Theme.Brush("DangerInk"));
                RenderPlan(res.Plan, res.Error);
                _serverInstallButton.IsEnabled = false;
                if (!string.IsNullOrWhiteSpace(res.Error)) LogError("Установка сервера не выполнена: " + res.Error);
            }
            else
            {
                HideServerResultForPending();
                _serverResultSummary.Text = "";
                ShowServerResult("Установка не выполнена", Theme.Brush("DangerInk"));
                RenderApply(res.Apply, res.Error);
                _serverInstallButton.IsEnabled = false;
                _serverPlan = null;
                if (!string.IsNullOrWhiteSpace(res.Error)) LogError("Ошибка установки сервера: " + res.Error);
            }
        }

        private void BuildJournal()
        {
            _journalTranslate = new TranslateTransform(0, 8);
            _journalPanel = MakeModalBorder(560, _journalTranslate, "Журнал");
            var grid = new Grid();
            grid.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            grid.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            grid.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            grid.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            var title = Text("Журнал", "Title");
            grid.Children.Add(title);
            var sub = new TextBlock { Text = "Фактические события профилей, ядра, сервера и sing-box", Foreground = Theme.Brush("Muted"), FontSize = 13, Margin = new Thickness(0, 5, 0, 10) };
            Grid.SetRow(sub, 1);
            grid.Children.Add(sub);
            _journalText = new TextBox
            {
                IsReadOnly = true,
                IsReadOnlyCaretVisible = false,
                BorderThickness = new Thickness(1),
                BorderBrush = Theme.Brush("Line"),
                Background = Brushes.White,
                Foreground = Theme.Brush("Ink"),
                FontFamily = new FontFamily("Cascadia Mono, Consolas"),
                FontSize = 12.5,
                TextWrapping = TextWrapping.Wrap,
                AcceptsReturn = true,
                VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
                HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
                Height = 260,
                Padding = new Thickness(8),
                IsTabStop = true
            };
            AutomationProperties.SetName(_journalText, "Журнал событий");
            Grid.SetRow(_journalText, 2);
            grid.Children.Add(_journalText);
            var buttons = new StackPanel { Orientation = Orientation.Horizontal, HorizontalAlignment = HorizontalAlignment.Right, Margin = new Thickness(0, 14, 0, 0) };
            var clear = new Button { Content = "Очистить", Style = Theme.Style("Action"), Margin = new Thickness(0, 0, 8, 0), Height = 38 };
            AutomationProperties.SetName(clear, "Очистить журнал");
            clear.Click += (s, e) => { _logEntries.Clear(); RefreshJournalIfOpen(); };
            buttons.Children.Add(clear);
            _journalCloseButton = new Button { Content = "Закрыть", Style = Theme.Style("Primary"), Height = 38 };
            AutomationProperties.SetName(_journalCloseButton, "Закрыть журнал");
            _journalCloseButton.Click += (s, e) => CloseModal();
            buttons.Children.Add(_journalCloseButton);
            Grid.SetRow(buttons, 3);
            grid.Children.Add(buttons);
            _journalPanel.Child = grid;
            _modalLayer.Children.Add(_journalPanel);
        }

        private void RefreshJournalIfOpen()
        {
            if (_journalText == null) return;
            if (_modalKind != ModalKind.Journal || !_modalPanelIsOpen(_journalPanel)) return;
            var lines = new List<string>();
            foreach (var e in _logEntries)
            {
                lines.Add(e.Time + "  " + (e.Error ? "ОШИБКА  " : "") + e.Text);
            }
            _journalText.Text = string.Join(Environment.NewLine, lines);
            _journalText.ScrollToEnd();
        }

        private bool _modalPanelIsOpen(Border panel)
        {
            return _modalLayer != null && _modalLayer.Visibility == Visibility.Visible && _modalVisible && panel != null && panel.Visibility == Visibility.Visible;
        }

        private void OpenJournal()
        {
            _modalInvoker = SafeModalInvoker(_journalButton);
            RefreshJournalIfOpen();
            OpenModal(ModalKind.Journal, _journalPanel, _journalTranslate, () =>
            {
                RefreshJournalIfOpen();
                if (_journalCloseButton != null) _journalCloseButton.Focus();
            });
            RefreshJournalIfOpen();
        }

        private void BuildSingBox()
        {
            _singBoxTranslate = new TranslateTransform(0, 8);
            _singBoxPanel = MakeModalBorder(510, _singBoxTranslate, "Внешний sing-box");
            var content = new StackPanel { Margin = new Thickness(0, 0, 4, 0) };
            content.Children.Add(Text("Внешний sing-box", "Title"));
            content.Children.Add(new TextBlock
            {
                Text = "Официальная сборка v1.14.11 с libcronet загружается отдельно и не встраивается в Relay.",
                Foreground = Theme.Brush("Muted"),
                TextWrapping = TextWrapping.Wrap,
                Margin = new Thickness(0, 5, 0, 12),
                FontSize = 13
            });
            _singBoxStatusText = new TextBlock { Text = "Проверка…", FontWeight = FontWeights.SemiBold, FontSize = 16 };
            content.Children.Add(_singBoxStatusText);
            _singBoxDetailText = new TextBlock
            {
                FontFamily = new FontFamily("Cascadia Mono, Consolas"),
                FontSize = 13,
                TextWrapping = TextWrapping.Wrap,
                Margin = new Thickness(0, 6, 0, 0),
                Foreground = Theme.Brush("Muted")
            };
            content.Children.Add(_singBoxDetailText);
            _singBoxResultText = new TextBlock
            {
                Foreground = Theme.Brush("DangerInk"),
                TextWrapping = TextWrapping.Wrap,
                Margin = new Thickness(0, 10, 0, 0),
                FontSize = 13
            };
            content.Children.Add(_singBoxResultText);
            var buttons = new StackPanel { Orientation = Orientation.Horizontal, HorizontalAlignment = HorizontalAlignment.Right, Margin = new Thickness(0, 18, 0, 0) };
            _singBoxRefreshButton = new Button { Content = "Проверить", Style = Theme.Style("Action"), Margin = new Thickness(0, 0, 8, 0) };
            AutomationProperties.SetName(_singBoxRefreshButton, "Проверить sing-box");
            _singBoxRefreshButton.Click += async (s, e) => await RefreshSingBoxStatusAsync(true);
            buttons.Children.Add(_singBoxRefreshButton);
            _singBoxInstallButton = new Button { Content = "Загрузить sing-box", Style = Theme.Style("Primary"), Margin = new Thickness(0, 0, 8, 0) };
            AutomationProperties.SetName(_singBoxInstallButton, "Загрузить sing-box");
            _singBoxInstallButton.Click += async (s, e) => await InstallSingBoxAsync();
            buttons.Children.Add(_singBoxInstallButton);
            _singBoxCloseButton = new Button { Content = "Закрыть", Style = Theme.Style("Action") };
            AutomationProperties.SetName(_singBoxCloseButton, "Закрыть sing-box");
            _singBoxCloseButton.Click += (s, e) => CloseModal();
            buttons.Children.Add(_singBoxCloseButton);
            content.Children.Add(buttons);
            var scroll = new ScrollViewer { VerticalScrollBarVisibility = ScrollBarVisibility.Auto, HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled, Focusable = false, MaxHeight = 420 };
            scroll.Content = content;
            _singBoxPanel.Child = scroll;
            _modalLayer.Children.Add(_singBoxPanel);
        }

        private void OpenSingBox()
        {
            _modalInvoker = SafeModalInvoker(_singBoxButton);
            _singBoxResultText.Text = "";
            _singBoxStatusText.Text = "Проверка…";
            _singBoxDetailText.Text = "";
            _singBoxInstallButton.IsEnabled = false;
            OpenModal(ModalKind.SingBox, _singBoxPanel, _singBoxTranslate, () =>
            {
                if (_singBoxRefreshButton != null) _singBoxRefreshButton.Focus();
            });
            var t = RefreshSingBoxStatusAsync(false);
        }

        private async Task RefreshSingBoxStatusAsync(bool logResult)
        {
            if (_singBoxBusy) return;
            _singBoxBusy = true;
            _singBoxRefreshButton.IsEnabled = false;
            _singBoxInstallButton.IsEnabled = false;
            _singBoxResultText.Foreground = Theme.Brush("Muted");
            _singBoxResultText.Text = "Проверка локального кэша…";
            SingBoxInfo info = null;
            try { info = await _backend.SingBoxStatusAsync(CancellationToken.None); }
            catch (Exception ex) { info = new SingBoxInfo { Installed = false, Error = Redaction.Clean(ex.Message) }; }
            _singBoxBusy = false;
            if (_modalKind != ModalKind.SingBox) return;
            _singBoxRefreshButton.IsEnabled = true;
            if (info != null && info.Installed)
            {
                _singBoxStatusText.Text = "sing-box " + (string.IsNullOrWhiteSpace(info.Version) ? "1.14.11" : info.Version) + " загружен";
                _singBoxDetailText.Text = (string.IsNullOrWhiteSpace(info.Platform) ? "" : info.Platform + Environment.NewLine) +
                    (string.IsNullOrWhiteSpace(info.BinaryPath) ? "" : info.BinaryPath + Environment.NewLine) +
                    (string.IsNullOrWhiteSpace(info.LibCronetPath) ? "" : info.LibCronetPath);
                _singBoxInstallButton.Content = "Загрузить заново";
                _singBoxInstallButton.IsEnabled = true;
                _singBoxResultText.Foreground = Theme.Brush("Muted");
                _singBoxResultText.Text = "Проверенный кэш готов; Naive+QUIC запускается через штатное ядро.";
                if (logResult) Log("sing-box проверен: кэш v" + info.Version);
            }
            else
            {
                _singBoxStatusText.Text = "sing-box не загружен";
                _singBoxDetailText.Text = info != null && !string.IsNullOrWhiteSpace(info.Platform) ? info.Platform : "";
                _singBoxInstallButton.Content = "Загрузить sing-box";
                _singBoxInstallButton.IsEnabled = true;
                _singBoxResultText.Foreground = info != null && !string.IsNullOrWhiteSpace(info.Error) ? Theme.Brush("DangerInk") : Theme.Brush("Muted");
                _singBoxResultText.Text = info != null && !string.IsNullOrWhiteSpace(info.Error) ? info.Error : "Загрузите официальную сборку v1.14.11 отдельно перед запуском Naive+QUIC.";
                if (logResult) Log(info != null && !string.IsNullOrWhiteSpace(info.Error) ? "Проверка sing-box: " + info.Error : "sing-box не загружен");
            }
        }

        private async Task InstallSingBoxAsync()
        {
            if (_singBoxBusy) return;
            _singBoxBusy = true;
            _singBoxRefreshButton.IsEnabled = false;
            _singBoxInstallButton.IsEnabled = false;
            _singBoxResultText.Foreground = Theme.Brush("Muted");
            _singBoxResultText.Text = "Загрузка официальной сборки v1.14.11…";
            Log("Загрузка sing-box v1.14.11 штатным механизмом");
            SingBoxInfo info = null;
            try { info = await _backend.SingBoxInstallAsync(CancellationToken.None); }
            catch (Exception ex) { info = new SingBoxInfo { Installed = false, Error = Redaction.Clean(ex.Message) }; }
            _singBoxBusy = false;
            if (_modalKind != ModalKind.SingBox) return;
            _singBoxRefreshButton.IsEnabled = true;
            if (info != null && info.Installed)
            {
                _singBoxStatusText.Text = "sing-box " + (string.IsNullOrWhiteSpace(info.Version) ? "1.14.11" : info.Version) + " загружен";
                _singBoxDetailText.Text = (string.IsNullOrWhiteSpace(info.Platform) ? "" : info.Platform + Environment.NewLine) +
                    (string.IsNullOrWhiteSpace(info.BinaryPath) ? "" : info.BinaryPath + Environment.NewLine) +
                    (string.IsNullOrWhiteSpace(info.LibCronetPath) ? "" : info.LibCronetPath);
                _singBoxInstallButton.Content = "Загрузить заново";
                _singBoxInstallButton.IsEnabled = true;
                _singBoxResultText.Foreground = Theme.Brush("Emerald");
                _singBoxResultText.Text = "sing-box загружен и проверен (SHA-256, libcronet).";
                Log("sing-box загружен: v" + info.Version + " " + info.Platform);
            }
            else
            {
                _singBoxStatusText.Text = "sing-box не загружен";
                _singBoxInstallButton.Content = "Загрузить sing-box";
                _singBoxInstallButton.IsEnabled = true;
                _singBoxResultText.Foreground = Theme.Brush("DangerInk");
                _singBoxResultText.Text = info != null && !string.IsNullOrWhiteSpace(info.Error) ? info.Error : "Загрузка не выполнена";
                LogError("Ошибка загрузки sing-box: " + (info != null ? info.Error : "неизвестная ошибка"));
            }
        }

        // Modal animation and focus control.
        private void CancelServerOperations()
        {
            if (_serverCts != null)
            {
                try { _serverCts.Cancel(); } catch { }
                try { _serverCts.Dispose(); } catch { }
                _serverCts = null;
            }
            _serverBusy = false;
            _serverOpId++;
            if (_serverCheckButton != null) { _serverCheckButton.IsEnabled = true; _serverCheckButton.Content = "Проверить"; }
            if (_serverInstallButton != null) _serverInstallButton.IsEnabled = _serverPlan != null && _serverPlan.Ready;
        }

        private void OpenModal(ModalKind kind, Border panel, TranslateTransform translate, Action afterOpened)
        {
            if (_modalKind == ModalKind.ServerSetup && kind != ModalKind.ServerSetup) CancelServerOperations();
            _modalAnimVersion++;
            bool wasSameVisible = panel.Visibility == Visibility.Visible && _modalLayer.Visibility == Visibility.Visible;
            _modalLayer.Children.OfType<Border>().ToList().ForEach(b => { if (b != panel) b.Visibility = Visibility.Collapsed; });
            _modalKind = kind;
            _modalVisible = true;
            _activeModalPanel = panel;
            _activeModalTranslate = translate;
            _modalLayer.Visibility = Visibility.Visible;
            panel.Visibility = Visibility.Visible;
            if (!wasSameVisible)
            {
                panel.Opacity = 0;
                translate.Y = 8;
                _modalLayer.Opacity = 0;
            }
            UpdateModalMaxHeights();
            int version = _modalAnimVersion;
            MotionFx.AnimateDouble(_modalLayer, UIElement.OpacityProperty, 1, MotionSpec.FormOpenOverlayMs, MotionCurve.EaseOut, Motion, "form-open-overlay", null);
            MotionFx.AnimateDouble(panel, UIElement.OpacityProperty, 1, MotionSpec.FormOpenOpacityMs, MotionCurve.EaseOut, Motion, "form-open-opacity", null);
            MotionFx.AnimateDouble(translate, TranslateTransform.YProperty, 0, MotionSpec.FormOpenTranslateMs, MotionCurve.EaseOut, Motion, "form-open-translate", null);
            if (afterOpened != null)
            {
                Dispatcher.BeginInvoke(new Action(() =>
                {
                    if (version == _modalAnimVersion && _modalVisible) afterOpened();
                }), DispatcherPriority.Input);
            }
        }

        private void CloseModal()
        {
            if (!_modalVisible || _activeModalPanel == null) return;
            int version = ++_modalAnimVersion;
            var panel = _activeModalPanel;
            var translate = _activeModalTranslate;
            _modalVisible = false;
            _modalKind = ModalKind.None;
            CancelServerOperations();
            Action finish = () =>
            {
                if (version != _modalAnimVersion || _modalVisible) return;
                panel.Visibility = Visibility.Collapsed;
                _modalLayer.Visibility = Visibility.Collapsed;
                _activeModalPanel = null;
                _activeModalTranslate = null;
                RestoreModalFocus();
            };
            if (!Motion.AnimationsEnabled)
            {
                panel.Opacity = 0;
                translate.Y = 6;
                _modalLayer.Opacity = 0;
                finish();
                return;
            }
            MotionFx.AnimateDouble(panel, UIElement.OpacityProperty, 0, MotionSpec.FormCloseMs, MotionCurve.EaseIn, Motion, "form-close-opacity", null);
            MotionFx.AnimateDouble(translate, TranslateTransform.YProperty, 6, MotionSpec.FormCloseMs, MotionCurve.EaseIn, Motion, "form-close-translate", null);
            MotionFx.AnimateDouble(_modalLayer, UIElement.OpacityProperty, 0, MotionSpec.FormCloseMs, MotionCurve.EaseIn, Motion, "form-close-overlay", finish);
        }

        private void CloseModalInstant()
        {
            if (_modalLayer == null) return;
            _modalVisible = false;
            _modalKind = ModalKind.None;
            CancelServerOperations();
            _modalAnimVersion++;
            if (_profileEditorPanel != null) _profileEditorPanel.Visibility = Visibility.Collapsed;
            if (_serverSetupPanel != null) _serverSetupPanel.Visibility = Visibility.Collapsed;
            if (_journalPanel != null) _journalPanel.Visibility = Visibility.Collapsed;
            if (_singBoxPanel != null) _singBoxPanel.Visibility = Visibility.Collapsed;
            if (_modalLayer != null) { _modalLayer.Opacity = 0; _modalLayer.Visibility = Visibility.Collapsed; }
            _activeModalPanel = null;
            _activeModalTranslate = null;
        }

        private void RestoreModalFocus()
        {
            var target = _modalInvoker as UIElement;
            if (target != null && target.IsVisible && target.IsEnabled)
            {
                target.Focus();
                Keyboard.Focus(target);
                return;
            }
            if (_createProfileButton != null && _createProfileButton.IsVisible)
            {
                _createProfileButton.Focus();
                Keyboard.Focus(_createProfileButton);
            }
        }

        private bool ModalIsOpen(int op)
        {
            return !_closing && _modalVisible && op == _serverOpId;
        }

        // Test/automation helpers for modal flows.
        internal void OpenProfileEditorForTest() { OpenProfileEditor(); }
        internal void OpenServerSetupForTest() { OpenServerSetup(); }
        internal void ReopenServerSetupForTest() { OpenServerSetup(); }
        internal void OpenJournalForTest() { OpenJournal(); }
        internal void OpenSingBoxForTest() { OpenSingBox(); }
        internal void CloseModalForTest() { CloseModal(); }
        internal bool ModalVisibleForTest { get { return _modalVisible; } }
        internal ModalKind ModalKindForTest { get { return _modalKind; } }
        internal Border ActiveModalPanelForTest { get { return _activeModalPanel; } }
        internal TranslateTransform ActiveModalTranslateForTest { get { return _activeModalTranslate; } }
        internal void FillProfileForTest(string name, string transport, string url, bool naive = false, string serverId = null)
        {
            _profileNameBox.Text = name;
            for (int i = 0; i < _profileTransportCombo.Items.Count; i++)
            {
                var ci = _profileTransportCombo.Items[i] as ComboBoxItem;
                if (ci != null && (string)ci.Tag == transport) { _profileTransportCombo.SelectedIndex = i; break; }
            }
            UpdateTransportFields();
            _urlBox.Text = url ?? "";
            if (naive)
            {
                _egressNaiveRadio.IsChecked = true;
                RefreshNaiveServerCombo();
                if (!string.IsNullOrEmpty(serverId))
                {
                    for (int i = 0; i < _naiveServerCombo.Items.Count; i++)
                    {
                        var ci = _naiveServerCombo.Items[i] as ComboBoxItem;
                        if (ci != null && (string)ci.Tag == serverId) { _naiveServerCombo.SelectedIndex = i; break; }
                    }
                }
            }
            else
            {
                _egressPcRadio.IsChecked = true;
            }
            UpdateEgressFields();
            UpdateProfileValidation();
        }
        internal void FillOnemeForTest(string name, string token, string uid, string url = "")
        {
            _profileNameBox.Text = name;
            for (int i = 0; i < _profileTransportCombo.Items.Count; i++)
            {
                var ci = _profileTransportCombo.Items[i] as ComboBoxItem;
                if (ci != null && (string)ci.Tag == "oneme") { _profileTransportCombo.SelectedIndex = i; break; }
            }
            UpdateTransportFields();
            _urlBox.Text = url;
            _tokenBox.Text = token;
            _uidBox.Text = uid;
            _egressPcRadio.IsChecked = true;
            UpdateEgressFields();
            UpdateProfileValidation();
        }
        internal void SaveProfileForTest() { SaveProfileFromEditor(); }
        internal bool ProfileSaveEnabledForTest { get { return _profileSaveButton != null && _profileSaveButton.IsEnabled; } }
        internal void SetServerFormForTest(string host, string port, string user, string domain, string keyPath = "")
        {
            _serverHostBox.Text = host;
            _serverPortBox.Text = port;
            _serverUserBox.Text = user;
            _serverDomainBox.Text = domain;
            _serverKeyPath = keyPath ?? "";
        }
        internal Task RunServerCheckForTest() { return RunServerPlanAsync(); }
        internal Task RunServerInstallForTest() { return RunServerApplyAsync(); }
        internal bool ServerInstallEnabledForTest { get { return _serverInstallButton != null && _serverInstallButton.IsEnabled; } }
        internal string ServerResultStatusTextForTest { get { return _serverResultStatus != null ? _serverResultStatus.Text : ""; } }
        internal string ServerPlanContentTextForTest
        {
            get
            {
                if (_serverPlanContent == null) return "";
                return string.Join("\n", _serverPlanContent.Children.OfType<TextBlock>().Select(t => t.Text));
            }
        }
        internal bool ServerPlanVisibleForTest { get { return _serverPlanScroll != null && _serverPlanScroll.Visibility == Visibility.Visible; } }
        internal string JournalTextForTest { get { return _journalText != null ? _journalText.Text : ""; } }
        internal string SingBoxStatusTextForTest { get { return _singBoxStatusText != null ? _singBoxStatusText.Text : ""; } }
        internal string SingBoxResultTextForTest { get { return _singBoxResultText != null ? _singBoxResultText.Text : ""; } }
        internal bool SingBoxInstallEnabledForTest { get { return _singBoxInstallButton != null && _singBoxInstallButton.IsEnabled; } }
        internal bool SingBoxBusyForTest { get { return _singBoxBusy; } }
        internal Task RunSingBoxInstallForTest() { return InstallSingBoxAsync(); }
        internal void CloseForTest() { CloseInstantForTest(); }
        internal bool IsFocusInsideModalForTest() { return IsFocusedInsideModalForTest; }
        internal string ModalPanelOpenedTextForTest
        {
            get
            {
                if (_activeModalPanel == null) return "";
                var name = AutomationProperties.GetName(_activeModalPanel);
                return name ?? "";
            }
        }
    }
}
