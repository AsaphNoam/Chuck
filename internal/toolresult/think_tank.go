package toolresult

import "strings"

// PrivateThinkTankResult marks a supervision response for direct tool delivery
// only. Adapter echoes must not enter the transcript or room capture.
const PrivateThinkTankResult = "_chuck_private_think_tank_result"

// PrivateThinkTankTool recognizes these tools at the display boundary only.
// Permission grants still use the registered server and exact tool identity.
func PrivateThinkTankTool(names ...string) string {
	for _, name := range names {
		name = strings.TrimPrefix(name, "chuck-messaging: ")
		if i := strings.LastIndex(name, "__"); i >= 0 {
			name = name[i+2:]
		}
		switch name {
		case "list_think_tank_options", "list_think_tanks", "list_think_tank_templates",
			"get_think_tank_template", "inspect_think_tank", "create_think_tank", "save_think_tank_template",
			"send_think_tank_message", "control_think_tank", "annotate_think_tank":
			return name
		}
	}
	return ""
}
