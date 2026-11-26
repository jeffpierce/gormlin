package browser

const CodePrivateTabAgentRefused = "ERR-BROWSER-PRIVATE-AGENT-ACCESS"

func PrivateRefusal(action string, changed bool) error {
	message := "This tab is private and agent access is off."
	if changed {
		message = "This tab is private. Agent access was switched off during the operation."
	}
	return newError(CodePrivateTabAgentRefused, action, message, nil)
}
