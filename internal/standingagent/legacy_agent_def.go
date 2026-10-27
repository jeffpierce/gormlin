package standingagent

import (
	"strconv"
	"strings"
)

// LegacyAgentDef is what an election-era agent_def body carried: a name,
// inline instructions text and persona/role references. It is read only to
// move such an agent into its three Palace entries.
type LegacyAgentDef struct {
	Name, Instructions             string
	PersonaDatabase, RoleDatabase  string
	PersonaMemoryID, RoleMemoryID  int64
	Enabled, Standing              *bool
	HasPersonaOrRoleOrInstructions bool
}

// ReadLegacyAgentDef tolerantly reads an old-format agent_def body. Unknown
// lines are skipped; it never fails.
func ReadLegacyAgentDef(content string) LegacyAgentDef {
	var out LegacyAgentDef
	block := ""
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimRight(raw, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		nested := strings.HasPrefix(line, "  ")
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		if !nested {
			block = ""
			switch key {
			case "persona", "role":
				if value == "" {
					block = key
				}
			case "name":
				out.Name = legacyString(value)
			case "instructions":
				out.Instructions = legacyString(value)
				out.HasPersonaOrRoleOrInstructions = true
			case "enabled", "standing":
				b := value == "true"
				if key == "enabled" {
					out.Enabled = &b
				} else {
					out.Standing = &b
				}
			}
			continue
		}
		if block == "" {
			continue
		}
		switch key {
		case "database":
			if block == "persona" {
				out.PersonaDatabase = legacyString(value)
			} else {
				out.RoleDatabase = legacyString(value)
			}
		case "memory_id":
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				continue
			}
			out.HasPersonaOrRoleOrInstructions = true
			if block == "persona" {
				out.PersonaMemoryID = n
			} else {
				out.RoleMemoryID = n
			}
		}
	}
	return out
}

func legacyString(raw string) string {
	if v, err := scalar(raw); err == nil {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return raw
}
