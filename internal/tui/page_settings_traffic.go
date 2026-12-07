package tui

import (
	"fmt"
	"strconv"
)

func (d *pageSettingsDialog) confirmSave() ModalAction {
	if d.draftTraffic.RetentionDays < d.originalTraffic.RetentionDays {
		d.confirmRetention = true
		return ModalNone
	}
	return ModalConfirm
}

func (d *pageSettingsDialog) trafficValue(field int) string {
	switch field {
	case 0:
		if d.draftTraffic.Enabled {
			return "[x]"
		}
		return "[ ]"
	case 1:
		return fmt.Sprintf("< %d >", d.draftTraffic.IntervalSeconds)
	default:
		if d.editingRetention {
			return "[" + d.retentionInput + "]"
		}
		return strconv.Itoa(d.draftTraffic.RetentionDays)
	}
}

func (d *pageSettingsDialog) trafficKey(key string) bool {
	switch key {
	case "enter", "space":
		switch d.focus.field {
		case 0:
			d.draftTraffic.Enabled = !d.draftTraffic.Enabled
		case 2:
			d.editingRetention = true
			d.retentionSelected = true
			d.retentionInput = strconv.Itoa(d.draftTraffic.RetentionDays)
		}
	case "left", "right":
		if d.focus.field == 1 {
			values := [...]int{5, 15, 30}
			for i, v := range values {
				if d.draftTraffic.IntervalSeconds == v {
					if key == "left" {
						i = max(0, i-1)
					} else {
						i = min(len(values)-1, i+1)
					}
					d.draftTraffic.IntervalSeconds = values[i]
					break
				}
			}
		}
	default:
		return false
	}
	d.clearSaveFeedback()
	return true
}
func (d *pageSettingsDialog) editRetention(key string) {
	switch key {
	case "esc":
		d.editingRetention = false
		d.clearSaveFeedback()
	case "enter":
		days, err := strconv.Atoi(d.retentionInput)
		if err != nil || days < 1 || days > 1000000 {
			d.err = "Enter a retention from 1 to 1000000 days"
			return
		}
		d.draftTraffic.RetentionDays = days
		d.editingRetention = false
		d.clearSaveFeedback()
	case "backspace", "ctrl+u":
		if d.retentionSelected || key == "ctrl+u" {
			d.retentionInput = ""
		} else if len(d.retentionInput) > 0 {
			d.retentionInput = d.retentionInput[:len(d.retentionInput)-1]
		}
		d.retentionSelected = false
		d.clearSaveFeedback()
	default:
		if len(key) != 1 || key[0] < '0' || key[0] > '9' {
			return
		}
		if d.retentionSelected {
			d.retentionInput = ""
			d.retentionSelected = false
		}
		if len(d.retentionInput) < 7 {
			d.retentionInput += key
		}
		d.clearSaveFeedback()
	}
}
