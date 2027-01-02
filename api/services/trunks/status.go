package trunks

import (
	"slices"
	"strings"

	"callsign/models"
)

// Fields reads the switch's answer to "sofia status gateway …".
func Fields(out string) map[string]string {
	field := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if name, value, ok := strings.Cut(line, "\t"); ok {
			field[strings.TrimSpace(name)] = strings.TrimSpace(value)
		}
	}
	return field
}

// State puts that answer in one word.
func State(out string) string {
	field := Fields(out)
	switch {
	case field["State"] == "":
		return "unknown"
	case slices.Contains([]string{"UNREGED", "TRYING", "REGISTER"}, field["State"]):
		return "connecting"
	case !strings.HasPrefix(field["Status"], "UP"):
		return "down"
	case field["State"] == "REGED":
		return "registered"
	case field["State"] == "NOREG":
		return "up"
	}
	return "down"
}

// Status is how a trunk is: up, registered, connecting, down, off,
// not_loaded or unknown.
func Status(gw *models.Gateway, out string) string {
	if !gw.Enabled {
		return "off"
	}
	if strings.Contains(out, "Invalid Gateway") {
		return "not_loaded"
	}
	status := State(out)
	if status == "up" && gw.Register {
		return "down" // it should be registered and isn't
	}
	return status
}
