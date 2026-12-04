package system

import (
	lipgloss "charm.land/lipgloss/v2"
	"context"
	"errors"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
)

func TestConfigOverrides_OpensDedicatedViewWithThreeEditors(t *testing.T) {
	m := New(&fakeClient{}, nil)
	m.SetSize(110, 32)
	m.SetSnapshot(protocol.Status{Capabilities: []string{"config-overrides-v1", protocol.CapabilityProxyAuth}}, protocol.CoreStatus{})
	m.SetMutationsEnabled(true)
	m.focusID = "config-overrides"
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	view := m.View()
	for _, want := range []string{"Configuration Overrides", "Authentication", "DNS Override", "YAML fragments"} {
		if !strings.Contains(view, want) {
			t.Fatalf("opening override page: missing %q", want)
		}
	}
	if !strings.Contains(view, "╭") || !strings.Contains(view, "╯") {
		t.Fatalf("override choices lack their section frame: %s", view)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.HelpMode() == "config-overrides" {
		t.Fatal("Escape did not return to System")
	}
}

type overrideRecordingClient struct {
	authRecordingClient
	fail        error
	previewFail error
	lines       []protocol.OverridePreviewLine
	saved       protocol.ConfigOverridesStatus
	previews    []protocol.ConfigOverridesPreviewRequest
	writes      []protocol.ConfigOverridesUpdateRequest
}

func (c *overrideRecordingClient) ConfigOverrides(context.Context) (protocol.ConfigOverridesStatus, error) {
	return c.saved, nil
}
func (c *overrideRecordingClient) UpdateConfigOverrides(_ context.Context, kind string, r protocol.ConfigOverridesUpdateRequest) (protocol.ConfigOverridesStatus, error) {
	c.writes = append(c.writes, r)
	if c.fail != nil {
		return protocol.ConfigOverridesStatus{}, c.fail
	}
	if kind == "dns" {
		c.saved.Config.DNS = r.DNS
	} else {
		c.saved.Config.Fragments = r.Fragments
	}
	c.saved.Revision++
	return c.saved, nil
}
func (c *overrideRecordingClient) PreviewConfigOverrides(_ context.Context, r protocol.ConfigOverridesPreviewRequest) (protocol.ConfigOverridesPreview, error) {
	c.previews = append(c.previews, r)
	if c.previewFail != nil {
		return protocol.ConfigOverridesPreview{}, c.previewFail
	}
	if c.lines != nil {
		return protocol.ConfigOverridesPreview{Revision: c.saved.Revision, Lines: c.lines}, nil
	}
	return protocol.ConfigOverridesPreview{Revision: c.saved.Revision, Lines: []protocol.OverridePreviewLine{{Text: "nameserver: [fixture]", Source: "fixture"}}}, nil
}

func runOverrideCmd(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			runOverrideCmd(t, m, c)
		}
	case ui.PageResultMsg:
		_, next := m.Update(msg.Result)
		runOverrideCmd(t, m, next)
	}
}
func pressOverride(t *testing.T, m *Model, key tea.KeyPressMsg) {
	t.Helper()
	_, c := m.Update(key)
	runOverrideCmd(t, m, c)
}
func openOverrideTest(t *testing.T, c *overrideRecordingClient, category int) *Model {
	m := New(c, func() string { return "op" })
	m.SetSize(112, 32)
	m.SetSnapshot(protocol.Status{Capabilities: []string{protocol.CapabilityConfigOverrides, protocol.CapabilityProxyAuth}}, protocol.CoreStatus{})
	m.SetMutationsEnabled(true)
	m.focusID = "config-overrides"
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	for range category {
		pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
	}
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	return m
}
func TestConfigOverrides_DNSFormPreviewsBeforeSavingWholeDraft(t *testing.T) {
	c := &overrideRecordingClient{saved: protocol.ConfigOverridesStatus{Revision: 8}}
	m := openOverrideTest(t, c, 1)
	if !strings.Contains(m.View(), "enhanced-mode") {
		t.Fatalf("DNS editor missing: %s", m.View())
	}
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	pressOverride(t, m, tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	if len(c.previews) == 0 || !c.previews[len(c.previews)-1].Full || len(c.writes) != 0 {
		t.Fatalf("previews=%v writes=%v", c.previews, c.writes)
	}
	pressOverride(t, m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if len(c.writes) != 1 || c.writes[0].IfRevision == nil || *c.writes[0].IfRevision != 8 || c.writes[0].DNS["enable"].Bool == nil || !*c.writes[0].DNS["enable"].Bool {
		t.Fatalf("saved=%+v", c.writes)
	}
}

func (c *overrideRecordingClient) PreviewProxyAuth(_ context.Context, _ protocol.ProxyAuthPreviewRequest) (protocol.ProxyAuthPreview, error) {
	return protocol.ProxyAuthPreview{Revision: c.saved.Revision, Lines: []protocol.ProxyAuthPreviewLine{{Field: "authentication", Target: "lab", Source: "Office", Text: "  - lab:••••"}}}, nil
}

func TestConfigOverrides_BothAuthenticationEntriesToggleFullPreview(t *testing.T) {
	for _, entry := range []string{"config-overrides", "proxy-auth"} {
		t.Run(entry, func(t *testing.T) {
			c := &overrideRecordingClient{}
			c.status = protocol.ProxyAuthStatus{Revision: 14, Config: protocol.ProxyAuthConfig{Mode: "follow", BypassMode: "follow"}}
			c.saved.Revision = 14
			m := New(c, nil)
			m.SetSize(140, 45)
			m.SetMutationsEnabled(true)
			m.SetSnapshot(protocol.Status{Capabilities: []string{protocol.CapabilityConfigOverrides, protocol.CapabilityProxyAuth, protocol.CapabilityProxyAuthPreview}}, protocol.CoreStatus{})
			m.focusID = entry
			pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
			if entry == "config-overrides" {
				pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
			}
			if !strings.Contains(m.View(), "Office") {
				t.Fatalf("missing fragment source in %s", entry)
			}
			pressOverride(t, m, tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
			if len(c.previews) == 0 {
				t.Fatal("full authentication preview was not requested")
			}
			req := c.previews[len(c.previews)-1]
			if req.Category != "auth" || req.Authentication == nil || !req.Full || req.Reveal {
				t.Fatalf("full request=%+v", req)
			}
			if !strings.Contains(m.View(), "Ctrl+O Focused preview") {
				t.Fatal("missing return shortcut")
			}
		})
	}
}

func TestConfigOverrides_ImportPasteReorderAndToggleOneListSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Lab.yaml")
	content := "# source comment\r\ndns:\r\n  enable: true\r\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	c := &overrideRecordingClient{saved: protocol.ConfigOverridesStatus{Revision: 3, Config: protocol.ConfigOverrides{Fragments: []protocol.OverrideFragment{{ID: "old", Name: "Home", Enabled: true, YAML: "rules: []\n"}}}}}
	m := openOverrideTest(t, c, 2)
	pressOverride(t, m, tea.KeyPressMsg{Code: 'i'})
	paste := func(s string) { _, cmd := m.Update(tea.PasteMsg{Content: s}); runOverrideCmd(t, m, cmd) }
	paste(path)
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(m.View(), "Lab.yaml") {
		t.Fatalf("import: %s", m.View())
	}
	pressOverride(t, m, tea.KeyPressMsg{Code: 'K', Text: "K"})
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeySpace})
	pressOverride(t, m, tea.KeyPressMsg{Code: 'r'})
	// Rename without touching the imported YAML.
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnd})
	paste(" edited")
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	pressOverride(t, m, tea.KeyPressMsg{Code: 'a'})
	paste("DNS")
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	paste("dns:\n  nameserver: [1.1.1.1]\n")
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	if len(c.writes) != 0 {
		t.Fatalf("draft changed persisted list: %v", c.writes)
	}
	pressOverride(t, m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	f := c.writes[0].Fragments
	if len(f) != 3 || f[0].YAML != content || f[0].Enabled || f[0].Name != "Lab.yaml edited" || f[1].ID != "old" || f[2].YAML != "dns:\n  nameserver: [1.1.1.1]\n" {
		t.Fatalf("saved fragments=%#v", f)
	}
}

func TestConfigOverrides_FailedSaveKeepsEditedYAML(t *testing.T) {
	c := &overrideRecordingClient{fail: errors.New("invalid fragment"), saved: protocol.ConfigOverridesStatus{Revision: 3}}
	m := openOverrideTest(t, c, 2)
	pressOverride(t, m, tea.KeyPressMsg{Code: 'a'})
	_, cmd := m.Update(tea.PasteMsg{Content: "Fixture"})
	runOverrideCmd(t, m, cmd)
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	_, cmd = m.Update(tea.PasteMsg{Content: "dns: [bad]"})
	runOverrideCmd(t, m, cmd)
	pressOverride(t, m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if !strings.Contains(m.View(), "invalid fragment") {
		t.Fatalf("missing failure: %s", m.View())
	}
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(m.View(), "dns: [bad]") {
		t.Fatalf("draft discarded: %s", m.View())
	}
}

func TestConfigOverrides_OpenTextEditorKeepsViewportOnResize(t *testing.T) {
	c := &overrideRecordingClient{saved: protocol.ConfigOverridesStatus{Config: protocol.ConfigOverrides{Fragments: []protocol.OverrideFragment{{ID: "test", Name: "test", YAML: "dns: {enable: true}", Enabled: true}}}}}
	m := openOverrideTest(t, c, 2)
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m.SetSize(56, 19)
	if w, h := lipgloss.Width(m.View()), lipgloss.Height(m.View()); w > 56 || h > 19 {
		t.Fatalf("editor outgrew resize: %dx%d", w, h)
	}
}

func TestConfigOverrides_FullDNSPreviewLocatesFocusedField(t *testing.T) {
	c := &overrideRecordingClient{saved: protocol.ConfigOverridesStatus{Revision: 3, ActiveName: "Office"}}
	for i := 0; i < 60; i++ {
		c.lines = append(c.lines, protocol.OverridePreviewLine{Field: "proxies", Text: "- proxy"})
	}
	c.lines = append(c.lines, protocol.OverridePreviewLine{Field: "dns.enable", Text: "  enable: true"})
	m := openOverrideTest(t, c, 1)
	m.SetSize(100, 16)
	pressOverride(t, m, tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	view := m.View()
	if !strings.Contains(view, "enable: true") || !strings.Contains(view, "Office") {
		t.Fatalf("full preview lost selection or subscription: %s", view)
	}
}

func TestConfigOverrides_ConflictRetainsDraftForReviewedRetry(t *testing.T) {
	c := &overrideRecordingClient{saved: protocol.ConfigOverridesStatus{Revision: 3}, fail: protocol.APIError{Code: protocol.CodeRevisionConflict, Message: "changed"}}
	m := openOverrideTest(t, c, 1)
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	c.saved.Revision = 4
	pressOverride(t, m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	c.fail = nil
	pressOverride(t, m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	req := c.writes[len(c.writes)-1]
	if *req.IfRevision != 4 || req.DNS["enable"].Bool == nil || !*req.DNS["enable"].Bool {
		t.Fatalf("retry lost draft or fresh revision: %+v", req)
	}
}

func TestConfigOverrides_RawYAMLPasteAndUnchangedEditorKeepFormatting(t *testing.T) {
	c := &overrideRecordingClient{saved: protocol.ConfigOverridesStatus{Revision: 3, Config: protocol.ConfigOverrides{Fragments: []protocol.OverrideFragment{{ID: "f", Name: "Example", Enabled: true}}}}}
	m := openOverrideTest(t, c, 2)
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	text := "# original\r\nexample: |\r\n  spaces\tthen tab\r\n"
	_, cmd := m.Update(tea.PasteMsg{Content: text})
	runOverrideCmd(t, m, cmd)
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	pressOverride(t, m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if got := c.writes[0].Fragments[0].YAML; got != text {
		t.Fatalf("source changed: %q", got)
	}
}

func TestConfigOverrides_AuthenticationConflictKeepsUnsavedCredentials(t *testing.T) {
	c := &authRecordingClient{status: protocol.ProxyAuthStatus{Revision: 8, Config: protocol.ProxyAuthConfig{Mode: "follow", BypassMode: "follow"}}}
	m := New(c, nil)
	m.auth = authUI{open: true, loaded: true, epoch: 2, status: protocol.ProxyAuthStatus{Revision: 7}, draft: protocol.ProxyAuthConfig{Mode: "enabled", Users: []protocol.ProxyAuthUser{{Username: "lab", Password: "pending-fixture"}}}}
	runOverrideCmd(t, m, m.handleAuthResult(authResultMsg{epoch: 2, mutation: true, err: protocol.APIError{Code: protocol.CodeRevisionConflict, Message: "changed"}}))
	if len(m.auth.draft.Users) != 1 || m.auth.draft.Users[0].Password != "pending-fixture" || m.auth.status.Revision != 8 {
		t.Fatal("conflict lost the authentication draft")
	}
}

func TestConfigOverrides_EnhancedModeNormalChoice(t *testing.T) {
	m := New(nil, nil)
	m.overrides = overrideUI{open: true, loaded: true, category: "dns", selected: 2, draft: protocol.ConfigOverrides{DNS: map[string]protocol.DNSFieldOverride{"enhanced-mode": {Operation: "set", Mode: "redir-host"}}}}
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	choice := m.overrides.draft.DNS["enhanced-mode"]
	if choice.Operation != "set" || choice.Mode != "normal" {
		t.Fatalf("normal unavailable: %+v", choice)
	}
}

func TestConfigOverrides_PreviewStyleShowsChangesAndSelectedField(t *testing.T) {
	m := New(nil, nil)
	m.overrides = overrideUI{category: "dns", preview: []protocol.OverridePreviewLine{
		{Field: "dns.enable", Text: "enable: true", Change: "added"},
		{Field: "dns.ipv6", Text: "ipv6: false", Change: "removed"},
	}}
	view := m.overridePreviewView(40, 8)
	if !strings.Contains(view, m.theme.PreviewFocus.Inherit(m.theme.Success).Width(40).Render("+ enable: true")) || !strings.Contains(view, m.theme.Danger.Render("- ipv6: false")) {
		t.Fatalf("missing focused addition or removal color: %q", view)
	}
}

func TestConfigOverrides_ImportChecksEntireEncodedDraftBeforeAccepting(t *testing.T) {
	c := &overrideRecordingClient{saved: protocol.ConfigOverridesStatus{Revision: 2026, Config: protocol.ConfigOverrides{Fragments: []protocol.OverrideFragment{{ID: "old", Name: "Existing", Enabled: true, YAML: strings.Repeat("x", 768<<10)}}}}}
	m := openOverrideTest(t, c, 2)
	// This file is well below the body size in bytes, but JSON escapes every '<' as six bytes.
	result := overrideImportMsg{epoch: m.overrides.epoch, name: "escaped.yaml", content: strings.Repeat("<", 48<<10)}
	_, cmd := m.Update(result)
	runOverrideCmd(t, m, cmd)
	if len(m.overrides.draft.Fragments) != 1 || !strings.Contains(m.overrides.notice, "1 MiB") {
		t.Fatal("oversized encoded import was accepted or did not report the cause")
	}
	result.content = strings.Repeat("y", 245<<10)
	_, cmd = m.Update(result)
	runOverrideCmd(t, m, cmd)
	if len(m.overrides.draft.Fragments) != 2 {
		t.Fatalf("valid near-limit import rejected: %s", m.overrides.notice)
	}
}

type duplicateAuthSource struct{ authRecordingClient }

func (duplicateAuthSource) PreviewProxyAuth(context.Context, protocol.ProxyAuthPreviewRequest) (protocol.ProxyAuthPreview, error) {
	return protocol.ProxyAuthPreview{Lines: []protocol.ProxyAuthPreviewLine{
		{Field: "authentication", Target: "lab"}, {Field: "authentication", Target: "other"}, {Field: "authentication", Target: "lab", Source: "Office"},
	}}, nil
}
func TestConfigOverrides_AuthenticationSourceUsesLastDuplicate(t *testing.T) {
	var result authResultMsg
	loadAuthSource(t.Context(), &duplicateAuthSource{}, true, &result)
	if len(result.sourceUsers) != 2 || result.sourceUsers[0].Username != "lab" || result.sourceUsers[0].BaseSource != "Office" || result.sourceUsers[1].Username != "other" {
		t.Fatalf("source mismatch: %+v", result.sourceUsers)
	}
}

func TestConfigOverrides_YAMLReadsClipboardForTerminalCtrlV(t *testing.T) {
	m := New(nil, nil)
	m.beginOverrideInput("YAML", "")
	key := tea.KeyPressMsg{Code: 'v', Text: "v", Mod: tea.ModCtrl}
	cmd := m.updateYAMLInput(key)
	if cmd == nil || reflect.ValueOf(cmd).Pointer() != reflect.ValueOf(ui.ReadClipboard).Pointer() {
		t.Fatal("terminal Ctrl+V did not request the raw clipboard")
	}
}

func TestConfigOverrides_ShortWindowFitsAndShowsPreviewShortcuts(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(42, 7)
	for _, tc := range []struct {
		tab  int
		kind string
	}{{1, "dns"}, {2, "fragments"}} {
		m.overrides = overrideUI{open: true, loaded: true, category: tc.kind, menu: tc.tab}
		if h := lipgloss.Height(m.View()); h > 7 {
			t.Errorf("%s needs %d lines", tc.kind, h)
		}
		if !strings.Contains(m.overrideHint(), "Ctrl+R reveal") {
			t.Errorf("%s hides reveal shortcut", tc.kind)
		}
	}
}
func TestConfigOverrides_AuthPreviewCacheTracksModeWhenPending(t *testing.T) {
	m := New(nil, nil)
	m.auth = authUI{previewPending: true}
	if got := strings.Join(m.authPreviewLines(60, 8), "\n"); !strings.Contains(got, "Preview only") {
		t.Fatalf("bad initial header: %s", got)
	}
	m.auth.previewFull = true
	if got := strings.Join(m.authPreviewLines(60, 8), "\n"); !strings.Contains(got, "Full preview") {
		t.Fatalf("unchanged cached header: %s", got)
	}
}
func TestConfigOverrides_ValidReplacementCharacterOccupiesOneEditableColumn(t *testing.T) {
	m := New(nil, nil)
	m.SetSize(100, 30)
	m.overrides = overrideUI{open: true, loaded: true, category: "fragments", menu: 2, draft: protocol.ConfigOverrides{Fragments: []protocol.OverrideFragment{{ID: "f", Name: "file", Enabled: true, YAML: "A�B"}}}}
	m.beginOverrideInput("YAML", "A�B")
	if !strings.Contains(m.View(), "A�B") {
		t.Fatalf("valid rune lost in editor: %s", m.View())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if got := m.inputDraft().Fragments[0].YAML; got != "AB" {
		t.Fatalf("backspace must remove one code point: %q", got)
	}
}

func TestConfigOverrides_FullAuthenticationPreviewPreservesRowTargets(t *testing.T) {
	c := &overrideRecordingClient{lines: []protocol.OverridePreviewLine{{Text: "lab:***", Field: "authentication", Target: "lab"}, {Text: "127.0.0.0/8", Field: "skip-auth-prefixes", Target: "127.0.0.0/8"}}}
	m := New(c, nil)
	m.auth = authUI{open: true, loaded: true, epoch: 1, previewSeq: 1, previewFull: true}
	runOverrideCmd(t, m, m.loadAuthPreview(authPreviewDueMsg{1, 1}))
	if len(m.auth.preview.Lines) != 2 || m.auth.preview.Lines[0].Target != "lab" || m.auth.preview.Lines[1].Target != "127.0.0.0/8" {
		t.Fatalf("full preview lost target: %+v", m.auth.preview.Lines)
	}
}

func TestConfigOverrides_EditorsUseRightPaneAndSwitchAtNarrowWidths(t *testing.T) {
	for _, tc := range []struct {
		category int
		heading  string
	}{{1, "DNS fields"}, {2, "Application order"}} {
		m := openOverrideTest(t, &overrideRecordingClient{}, tc.category)
		m.SetSize(122, 28)
		view := m.View()
		if lipgloss.Width(view) != 120 || lipgloss.Height(view) != 28 ||
			!strings.Contains(view, tc.heading) || !strings.Contains(view, "Focused preview") ||
			strings.Contains(view, m.FooterHints()) {
			t.Fatalf("wide editor does not fill the shell or distinguish controls and preview:\n%s", view)
		}
		m.SetSize(54, 14)
		if view := m.View(); !strings.Contains(view, tc.heading) || strings.Contains(view, "Focused preview") {
			t.Fatalf("narrow controls: %s", view)
		}
		pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
		if view := m.View(); !strings.Contains(view, "Focused preview") || strings.Contains(view, tc.heading) ||
			!strings.Contains(view, "nameserver: [fixture]") || lipgloss.Height(view) != 14 {
			t.Fatalf("narrow preview: %s", view)
		}
	}
}

func TestConfigOverrides_DNSModePickerPreviewsOnlyAcceptedChoice(t *testing.T) {
	c := &overrideRecordingClient{}
	m := openOverrideTest(t, c, 1)
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if view := m.View(); !strings.Contains(view, "Choose mode") || !strings.Contains(view, "Remove field") {
		t.Fatalf("missing DNS choices: %s", view)
	}
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if len(c.previews) != 1 || !strings.Contains(m.View(), "No changes") {
		t.Fatal("browsing modes changed the draft")
	}
	for range 3 {
		pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
	}
	pressOverride(t, m, tea.KeyPressMsg{Code: 'm'})
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	_, cmd := m.Update(tea.PasteMsg{Content: "fixture.test"})
	runOverrideCmd(t, m, cmd)
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	req := c.previews[len(c.previews)-1].DNS["nameserver"]
	if req.Operation != "append" || !reflect.DeepEqual(req.Servers, []string{"fixture.test"}) || len(c.writes) != 0 {
		t.Fatalf("wrong DNS draft: %+v", req)
	}
}

func TestConfigOverrides_AddFragmentFromListAndCancelSource(t *testing.T) {
	c := &overrideRecordingClient{saved: protocol.ConfigOverridesStatus{Config: protocol.ConfigOverrides{
		Fragments: []protocol.OverrideFragment{{ID: "kept", Name: "Office", Enabled: true, YAML: "rules: []"}},
	}}}
	m := openOverrideTest(t, c, 2)
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if view := m.View(); !strings.Contains(view, "New fragment name") {
		t.Fatalf("missing add form:\n%s", view)
	}
	_, cmd := m.Update(tea.PasteMsg{Content: "Travel"})
	runOverrideCmd(t, m, cmd)
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if view := m.View(); !strings.Contains(view, "Edit YAML · Travel") {
		t.Fatalf("missing named source editor:\n%s", view)
	}
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if view := m.View(); strings.Contains(view, "Travel") || !strings.Contains(view, "No changes") || len(c.writes) > 0 {
		t.Fatalf("canceled creation left a draft fragment:\n%s", view)
	}
}

func TestConfigOverrides_MultilineDraftGetsFullWidthAndRoundTripsPreview(t *testing.T) {
	for _, width := range []int{120, 54} {
		c := &overrideRecordingClient{saved: protocol.ConfigOverridesStatus{Config: protocol.ConfigOverrides{
			Fragments: []protocol.OverrideFragment{{ID: "f", Name: "Office", Enabled: true}},
		}}}
		m := openOverrideTest(t, c, 2)
		m.SetSize(width, 17)
		pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
		source := "rule: " + strings.Repeat("x", width-22)
		_, cmd := m.Update(tea.PasteMsg{Content: source})
		runOverrideCmd(t, m, cmd)
		if view := m.View(); !strings.Contains(view, source) || strings.Contains(view, "Focused preview") {
			t.Fatalf("source lost its full-width viewport:\n%s", view)
		}
		pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyLeft})
		pressOverride(t, m, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
		if view := m.View(); !strings.Contains(view, "Focused preview") || !strings.Contains(view, "nameserver: [fixture]") {
			t.Fatalf("missing draft preview:\n%s", view)
		}
		pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
		pressOverride(t, m, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
		_, cmd = m.Update(tea.PasteMsg{Content: "!"})
		runOverrideCmd(t, m, cmd)
		pressOverride(t, m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		if len(c.writes) != 1 || c.writes[0].Fragments[0].YAML != source[:len(source)-1]+"!x" {
			t.Fatal("preview navigation moved the source cursor or wrote prematurely")
		}
	}
}

func TestConfigOverrides_FragmentPreviewLabelsConsecutiveSourcesOnce(t *testing.T) {
	c := &overrideRecordingClient{saved: protocol.ConfigOverridesStatus{Config: protocol.ConfigOverrides{
		Fragments: []protocol.OverrideFragment{{ID: "dns", Name: "Office DNS", Enabled: true}},
	}}}
	for range 40 {
		c.lines = append(c.lines, protocol.OverridePreviewLine{Text: "  - fixture", Source: "Office DNS"})
	}
	m := openOverrideTest(t, c, 2)
	m.SetSize(90, 15)
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	for _, key := range []rune{tea.KeyDown, tea.KeyPgDown} {
		pressOverride(t, m, tea.KeyPressMsg{Code: key})
		// One occurrence in the list and one in the visible range of YAML.
		if got := strings.Count(m.View(), "Office DNS"); got != 2 {
			t.Fatalf("source displayed %d times:\n%s", got, m.View())
		}
	}
}

func TestConfigOverrides_NarrowControlsReportPreviewFailure(t *testing.T) {
	for _, category := range []int{1, 2} {
		m := openOverrideTest(t, &overrideRecordingClient{previewFail: errors.New("broken fixture")}, category)
		m.SetSize(54, 14)
		if view := m.View(); !strings.Contains(view, "Preview failed · Tab view details") {
			t.Fatalf("missing preview failure in category %d:\n%s", category, view)
		}
		pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
		if view := m.View(); !strings.Contains(view, "broken fixture") {
			t.Fatalf("missing cause in preview:\n%s", view)
		}
	}
}

func TestConfigOverrides_PreviewFailureDuringDiscardAndSaveShowsCause(t *testing.T) {
	m := openOverrideTest(t, &overrideRecordingClient{previewFail: errors.New("broken fixture")}, 1)
	m.SetSize(54, 14)
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	check := func(status string) {
		t.Helper()
		view := m.View()
		if !strings.Contains(view, status) || !strings.Contains(view, "Preview failed · broken fixture") || strings.Contains(view, "Tab view details") {
			t.Fatalf("incorrect preview feedback during %q:\n%s", status, view)
		}
	}
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	check("Discard changes?")
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	_, cmd := m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	check("Working…")
	runOverrideCmd(t, m, cmd)
}
