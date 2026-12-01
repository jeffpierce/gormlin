package gemini

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type wireRequest struct {
	Contents          []wireContent         `json:"contents"`
	Tools             []wireTool            `json:"tools,omitempty"`
	SystemInstruction *wireContent          `json:"systemInstruction,omitempty"`
	GenerationConfig  *wireGenerationConfig `json:"generationConfig,omitempty"`
}
type wireGenerationConfig struct {
	CandidateCount  int                 `json:"candidateCount"`
	MaxOutputTokens int                 `json:"maxOutputTokens,omitempty"`
	Temperature     *float32            `json:"temperature,omitempty"`
	ThinkingConfig  *wireThinkingConfig `json:"thinkingConfig,omitempty"`
}
type wireContent struct {
	Role  string     `json:"role,omitempty"`
	Parts []wirePart `json:"parts"`
}
type wirePart struct {
	Text                string                `json:"text,omitempty"`
	Thought             bool                  `json:"thought,omitempty"`
	ThoughtSignature    string                `json:"thoughtSignature,omitempty"`
	InlineData          json.RawMessage       `json:"inlineData,omitempty"`
	FileData            json.RawMessage       `json:"fileData,omitempty"`
	ExecutableCode      json.RawMessage       `json:"executableCode,omitempty"`
	CodeExecutionResult json.RawMessage       `json:"codeExecutionResult,omitempty"`
	VideoMetadata       json.RawMessage       `json:"videoMetadata,omitempty"`
	FunctionCall        *wireFunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse    *wireFunctionResponse `json:"functionResponse,omitempty"`
	textPresent         bool
}

type wireFunctionCall struct {
	ID   string          `json:"id,omitempty"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}
type wireFunctionResponse struct {
	ID       string         `json:"id,omitempty"`
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}
type wireTool struct {
	FunctionDeclarations []wireFunctionDeclaration `json:"functionDeclarations"`
}
type wireFunctionDeclaration struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parametersJsonSchema"`
}

type requestBuilder struct {
	contents          []wireContent
	systemInstruction *wireContent
	calls             map[seam.OpaqueID]seam.ToolCall
	binding           seam.BindingCoordinate
	current           bool
	plan              *requestPlan
	// route, pending, answered: earlier generated images bound for a user-role
	// content once every call so far has its response (request_model_images.go).
	route    *seam.RouteModelCoordinate
	pending  []wirePart
	held     []provider.HeldGeneratedImage // the images in pending, counted once placed
	heldSize int64
	answered int
}

// requestPlan is the adapter's record of the decisions it made while encoding:
// what went on the system channel, what history it projected away, what media
// it attached or withheld, and which thinking control it sent. It holds kinds,
// counts and sizes only, never instruction or transcript text.
type requestPlan struct {
	systemParts    []systemPart
	systemFolded   bool
	toolCount      int
	toolsOmitted   string
	projection     projectionStats
	media          mediaStats
	thinking       thinkingPlan
	outputCap      int
	contentsByRole map[string]int
	generated      provider.GeneratedImageReplay
}

type systemPart struct {
	kind  string
	bytes int
}

func buildRequest(req seam.DispatchRequest, fallback func() []seam.ToolDefinition) ([]byte, *requestPlan, error) {
	plan := &requestPlan{contentsByRole: map[string]int{}}
	b := requestBuilder{calls: map[seam.OpaqueID]seam.ToolCall{}, binding: req.Binding, plan: plan, route: req.RouteModel}
	model := strings.TrimPrefix(req.Binding.VendorModelID, "models/")
	profile := chatProfileFor(model)
	// Every instruction source gets its own system part: a standing agent's
	// definition must survive host context, goal, inbox-trust and recovery text.
	if req.AgentDefinition != nil {
		b.system("standing_agent", provider.ComposeStandingAgentInstructions(req.AgentDefinition.EffectiveInstructions()))
	}
	if host := provider.HostContextInstructions(req); host != "" {
		b.system("host_context", host)
	}
	if req.History.Recovery != nil && req.History.Recovery.Text != "" {
		b.system("recovery", req.History.Recovery.Text)
	}
	for _, entry := range req.History.Entries {
		if entry.WorkingTurns != nil {
			if err := b.working(*entry.WorkingTurns); err != nil {
				return nil, plan, err
			}
		} else {
			if err := b.turn("user", entry.Input); err != nil {
				return nil, plan, err
			}
			if entry.Response != nil {
				if err := b.turn("model", *entry.Response); err != nil {
					return nil, plan, err
				}
			}
		}
	}
	b.current = true
	if req.WorkingTurns != nil {
		if err := b.working(*req.CurrentPromptWorkingTurns()); err != nil {
			return nil, plan, err
		}
	} else if err := b.turn("user", req.CurrentPromptInput()); err != nil {
		return nil, plan, err
	}
	b.finishPending()
	generation := &wireGenerationConfig{CandidateCount: 1}
	if req.MaxTokens > 0 {
		generation.MaxOutputTokens = int(req.MaxTokens)
	}
	plan.outputCap = generation.MaxOutputTokens
	if req.Temperature != nil {
		temperature := float32(*req.Temperature)
		generation.Temperature = &temperature
	}
	thinking, thinkingPlan, err := thinkingConfig(req, model)
	if err != nil {
		return nil, plan, err
	}
	generation.ThinkingConfig, plan.thinking = thinking, thinkingPlan
	if !profile.systemInstruction {
		b.foldSystemIntoFirstUserTurn()
	}
	body := wireRequest{Contents: b.contents, SystemInstruction: b.systemInstruction, GenerationConfig: generation}
	definitions := []seam.ToolDefinition(nil)
	if req.Purpose == "context_compaction" {
		definitions = nil
	} else if req.HostTools != nil {
		definitions, _ = req.HostTools.Advertised(false)
	} else if fallback != nil {
		definitions = fallback()
	}
	if len(definitions) > 0 && !profile.functionCalling {
		plan.toolsOmitted = profile.note
		definitions = nil
	}
	if len(definitions) > 0 {
		if err := b.tools(definitions, &body); err != nil {
			return nil, plan, err
		}
		plan.toolCount = len(body.Tools[0].FunctionDeclarations)
	}
	for _, content := range b.contents {
		plan.contentsByRole[content.Role]++
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, plan, refuseDetail("request_encoding_failed", "request JSON encoding failed")
	}
	if len(raw) > maxRequestBytes {
		return nil, plan, refuseDetail("request_size_exceeded", fmt.Sprintf("encoded request is %d bytes, over Gormlin's own %d byte Gemini request bound (inline media %d bytes)", len(raw), maxRequestBytes, plan.media.bytes))
	}
	return raw, plan, nil
}

// system appends one instruction part. Assigning a new systemInstruction here
// would silently replace an earlier source (the standing agent's definition).
func (b *requestBuilder) system(kind, text string) {
	if b.systemInstruction == nil {
		b.systemInstruction = &wireContent{}
	}
	b.systemInstruction.Parts = append(b.systemInstruction.Parts, wirePart{Text: text})
	b.plan.systemParts = append(b.plan.systemParts, systemPart{kind: kind, bytes: len(text)})
}

// foldSystemIntoFirstUserTurn serves models that reject systemInstruction
// (Gemma on the Gemini API): the same instruction parts lead the first user
// turn, labelled as instructions, instead of being dropped.
func (b *requestBuilder) foldSystemIntoFirstUserTurn() {
	if b.systemInstruction == nil || len(b.systemInstruction.Parts) == 0 {
		return
	}
	parts := []wirePart{{Text: "Instructions for this conversation (Gormlin system instructions; this model has no separate system channel):", textPresent: true}}
	parts = append(parts, b.systemInstruction.Parts...)
	if len(b.contents) > 0 && b.contents[0].Role == "user" {
		b.contents[0].Parts = append(parts, b.contents[0].Parts...)
	} else {
		b.contents = append([]wireContent{{Role: "user", Parts: parts}}, b.contents...)
	}
	b.systemInstruction = nil
	b.plan.systemFolded = true
}

func (b *requestBuilder) working(sequence seam.WorkingTurnSequence) error {
	for _, turn := range sequence.Turns {
		if err := b.turn(roleFor(turn.Role), turn.Content); err != nil {
			return err
		}
	}
	return nil
}

func roleFor(role seam.WorkingTurnRole) string {
	if role == seam.WorkingTurnAssistant {
		return "model"
	}
	return "user"
}

func (b *requestBuilder) tools(definitions []seam.ToolDefinition, body *wireRequest) error {
	definitions = append([]seam.ToolDefinition(nil), definitions...)
	sort.SliceStable(definitions, func(i, j int) bool { return definitions[i].Name < definitions[j].Name })
	seen := map[string]bool{}
	tool := wireTool{}
	for _, d := range definitions {
		if !boundedToken(d.Name, 128) || seen[d.Name] || !jsonObject(d.InputSchema) {
			name := d.Name
			if len(name) > 128 {
				name = name[:128]
			}
			return refuseDetail("invalid_tool_definition", "tool "+strconv.Quote(name)+" has an invalid or duplicate name or a non-object schema")
		}
		seen[d.Name] = true
		tool.FunctionDeclarations = append(tool.FunctionDeclarations, wireFunctionDeclaration{Name: d.Name, Description: d.Description, Parameters: append(json.RawMessage(nil), d.InputSchema...)})
	}
	if len(tool.FunctionDeclarations) > 0 {
		body.Tools = []wireTool{tool}
	}
	return nil
}

func jsonObject(raw []byte) bool {
	var v map[string]json.RawMessage
	return json.Unmarshal(bytes.TrimSpace(raw), &v) == nil && v != nil
}
