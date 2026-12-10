package main

import (
	"encoding/json"
	"strings"
	"time"
	"unicode"

	"github.com/JeremiahM37/lectern/v2/internal/console"
	"github.com/charmbracelet/x/ansi"
)

// Names are display text, never terminal escapes or tmux format programs.
func cleanAttachmentName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, ansi.Strip(name))
	return strings.Join(strings.Fields(name), " ")
}

// Fetch once when attaching; this adds no polling or background collector.
func attachmentName(controls nativeControls) string {
	fallback := controls.Kind + " #" + controls.ID
	if controls.Base == "" {
		return fallback
	}
	client := console.New(controls.Base, controls.Token)
	client.HTTP.Timeout = 2 * time.Second
	data, err := client.JSON("GET", "/term/"+controls.Kind+"/"+controls.ID+"/info", nil)
	if err != nil {
		return fallback
	}
	var info struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(data, &info) == nil {
		if name := cleanAttachmentName(info.Name); name != "" {
			return name
		}
	}
	return fallback
}
