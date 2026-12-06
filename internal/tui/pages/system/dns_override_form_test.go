package system

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
)

func TestDNSOverride_FieldDescriptionsAndInlinePicker(t *testing.T) {
	m := openOverrideTest(t, &overrideRecordingClient{}, 1)
	m.SetSize(148, 40)
	view := ansi.Strip(m.View())
	for _, label := range []string{"DNS resolver", "IPv6 responses", "Inherit ▾", "[Cancel]", "[Save]"} {
		if !strings.Contains(view, label) {
			t.Fatalf("missing %q:\n%s", label, view)
		}
	}
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	view = ansi.Strip(m.View())
	field, picker, following := strings.Index(view, "IPv6 responses"), strings.Index(view, "Choose mode"), strings.Index(view, "Enhanced mode")
	if field < 0 || picker <= field || following <= picker {
		t.Fatalf("picker must expand beneath its field:\n%s", view)
	}
}

func TestDNSOverride_PreviewAnchorsFieldAfterLongList(t *testing.T) {
	c := &overrideRecordingClient{}
	for range 80 {
		c.lines = append(c.lines, protocol.OverridePreviewLine{Field: "dns.fake-ip-filter", Source: "Office", Text: "- fixture.example"})
	}
	c.lines = append(c.lines, protocol.OverridePreviewLine{Field: "dns.ipv6", Source: "Office", Text: "ipv6: false"})
	for _, width := range []int{142, 54} {
		m := openOverrideTest(t, c, 1)
		m.SetSize(width, 22)
		pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
		if width < 80 {
			pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
		}
		view := ansi.Strip(m.View())
		pane := strings.Split(view, "Focused preview")
		if len(pane) != 2 || !strings.Contains(pane[1], "ipv6: false") || strings.Contains(pane[1], "fixture.example") {
			t.Fatalf("selected key buried by unrelated list at %d columns:\n%s", width, view)
		}
		if width >= 80 {
			pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
			_ = m.View()
		}
		pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyUp})
		if !strings.Contains(ansi.Strip(m.View()), "fixture.example") {
			t.Fatal("manual scroll cannot reach earlier DNS entries")
		}
	}
}

func TestDNSOverride_FooterSaveAndCancelFollowFieldNavigation(t *testing.T) {
	c := &overrideRecordingClient{}
	m := openOverrideTest(t, c, 1)
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	for range len(dnsFields) {
		pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
	}
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(m.View(), "Discard changes?") || len(c.writes) != 0 {
		t.Fatal("Cancel did not protect the draft")
	}
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	pressOverride(t, m, tea.KeyPressMsg{Code: 'm'})
	if !strings.Contains(m.View(), "Choose mode") {
		t.Fatal("Keep editing did not return focus to the field")
	}
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	pressOverride(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(c.writes) != 1 || c.writes[0].DNS["enable"].Bool == nil || !*c.writes[0].DNS["enable"].Bool {
		t.Fatal("Save did not submit the edited form")
	}
	pressOverride(t, m, tea.KeyPressMsg{Code: 'm'})
	if !strings.Contains(m.View(), "Choose mode") {
		t.Fatal("successful save did not return focus to the field")
	}
}

func TestDNSOverride_LegendMatchesPreviewScope(t *testing.T) {
	c := &overrideRecordingClient{lines: []protocol.OverridePreviewLine{{Field: "dns.enable", Source: "Office", Text: "enable: true"}}}
	m := openOverrideTest(t, c, 1)
	if view := ansi.Strip(m.View()); !strings.Contains(view, "Read-only YAML") || strings.Contains(view, "Passwords masked") {
		t.Fatalf("focused DNS legend: %s", view)
	}
	pressOverride(t, m, tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	if !strings.Contains(m.View(), "Passwords masked") {
		t.Fatal("missing full-preview masking state")
	}
	pressOverride(t, m, tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if !strings.Contains(m.View(), "Passwords visible") {
		t.Fatal("missing full-preview reveal state")
	}
}
