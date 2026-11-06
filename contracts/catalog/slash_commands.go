package catalog

import (
	_ "embed"
	"encoding/json"
	"sync"
)

//go:embed slash-commands.v1.json
var slashCommandsJSON []byte

// SlashCommand is one row of slash-commands.v1.json, the only definition of the
// chat composer's slash commands. The shell reads the same file.
type SlashCommand struct {
	Text        string `json:"text"`
	Description string `json:"description"`
	// Handler is "host" (sent as message text, recognized by the host) or
	// "frontend" (handled by the composer, never sent).
	Handler string `json:"handler"`
	// Method is the compaction method a host command starts ("controlled" or "summarize").
	Method string `json:"method"`
	// TakesMessage is true when the command prefixes the message typed after it.
	TakesMessage bool `json:"takes_message"`
	Common       bool `json:"common"`
	RunOnEnter   bool `json:"run_on_enter"`
}

// SlashCommands returns every slash command in the order the file lists them.
func SlashCommands() []SlashCommand { return loadSlashCommands() }

var loadSlashCommands = sync.OnceValue(func() []SlashCommand {
	var file struct {
		Commands []SlashCommand `json:"commands"`
	}
	if err := json.Unmarshal(slashCommandsJSON, &file); err != nil {
		panic("catalog: slash-commands.v1.json: " + err.Error())
	}
	return file.Commands
})

// HostSlashMethod returns the method of the host-handled slash command whose
// text is exactly text, or "" when text is not one.
func HostSlashMethod(text string) string {
	for _, c := range SlashCommands() {
		if c.Handler == "host" && c.Text == text {
			return c.Method
		}
	}
	return ""
}
