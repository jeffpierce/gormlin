package outcome

// refusalSentences words each local request-building refusal. The codes are
// Gormlin's own closed vocabulary (provider.RequestRefusal.Reason); the text is
// fixed and never interpolates transcript or provider content. Each sentence
// says what was wrong and what to do. Every refusal happens before any
// provider request is sent.
var refusalSentences = map[string]string{
	"tool_call_without_result":         "This conversation has a tool call with no recorded result, and the provider requires one. No request was sent. Gormlin normally closes such calls itself on resume; send again, or start a new conversation if it persists.",
	"tool_result_call_not_found":       "This conversation has a tool result whose tool call is missing from the history. No request was sent. Send again from an earlier message, or start a new conversation.",
	"invalid_tool_result_history":      "A tool result in this conversation's history is malformed. No request was sent. Send again from an earlier message, or start a new conversation.",
	"invalid_tool_call_history":        "A tool call in this conversation's history is malformed. No request was sent. Send again from an earlier message, or start a new conversation.",
	"duplicate_tool_call_history":      "This conversation's history repeats a tool call ID. No request was sent. Send again from an earlier message, or start a new conversation.",
	"unknown_tool_identity_source":     "A tool call in this conversation's history has an unrecognized identity. No request was sent. Send again from an earlier message, or start a new conversation.",
	"unsupported_content_block":        "This conversation's history contains a content block this provider cannot accept. No request was sent. Switch to a provider that supports it, or start a new conversation.",
	"unsupported_content_kind":         "This conversation's history contains a content kind this provider cannot accept. No request was sent. Switch to a provider that supports it, or start a new conversation.",
	"unsupported_turn_role":            "This conversation's history has a turn role this provider cannot accept. No request was sent. Start a new conversation.",
	"invalid_text_block":               "A text block in this conversation's history is malformed. No request was sent. Send again from an earlier message, or start a new conversation.",
	"unsupported_image_input":          "This conversation includes an image this model or route cannot accept. No request was sent. Choose a model that accepts images, or remove the image.",
	"image_input_not_accepted":         "Images are not sent to the selected model, so this message was not sent. No request was sent. Remove the attached image to send the text, or choose a model the model picker marks \"Accepts images\".",
	"unsupported_reasoning_block":      "This conversation's saved reasoning cannot be replayed to this model. No request was sent. Switch back to the original model, or start a new conversation.",
	"invalid_reasoning_continuation":   "This conversation's saved reasoning continuation is invalid. No request was sent. Start a new conversation.",
	"invalid_reasoning_summary":        "This conversation's saved reasoning summary is invalid. No request was sent. Start a new conversation.",
	"invalid_history_item":             "A saved provider item in this conversation's history is invalid. No request was sent. Start a new conversation.",
	"invalid_tool_definition":          "A tool definition Gormlin tried to send is malformed. No request was sent. Check the enabled tools and MCP servers in Admin.",
	"image_type_unsupported":           "An image in this conversation is a type this provider cannot accept (it takes PNG, JPEG, GIF, or WebP). No request was sent. Convert or remove the image.",
	"image_too_large":                  "An image in this conversation is larger than this provider accepts. No request was sent. Use a smaller image, or remove it.",
	"image_data_invalid":               "An image in this conversation is empty or corrupt in Gormlin's saved copy. No request was sent. Remove the image and attach it again.",
	"image_attachment_limit":           "The images attached to this message are more than one request can carry (32 images, 18 MiB in total). No request was sent. Attach fewer or smaller images, or split them across messages.",
	"image_object_unavailable":         "Gormlin's saved copy of an image in this conversation is missing or damaged. No request was sent. Start a new conversation; the \"message: image input refused\" log line names the image.",
	"image_reference_invalid":          "An image in this conversation has a malformed saved reference (its object address, size, or type), so Gormlin cannot read it. No request was sent. Remove the image and attach it again, or start a new conversation. Gormlin's log has the cause (search for image_reference_invalid).",
	"image_store_unavailable":          "Gormlin's image store is not available in this session, so it cannot read the images in this conversation. No request was sent. Restart Gormlin. Gormlin's log has the cause (search for image_store_unavailable).",
	"pdf_input_not_accepted":           "The selected model route cannot take a PDF natively, so this message was not sent. No request was sent. Remove the PDF to send the text, or choose an Anthropic or Gemini model.",
	"attachment_object_unavailable":    "Gormlin's saved copy of a file attached in this conversation is missing or damaged. No request was sent. Attach the file again, or start a new conversation. Gormlin's log has the cause (search for attachment_object_unavailable).",
	"attachment_reference_invalid":     "A file attached in this conversation has a malformed saved reference, so Gormlin cannot read it. No request was sent. Remove the file and attach it again. Gormlin's log has the cause (search for attachment_reference_invalid).",
	"invalid_request_setting":          "A request setting (effort or temperature) is not valid. No request was sent. Check the model's effort and temperature settings.",
	"request_size_exceeded":            "The request is larger than Gormlin will send. No request was sent. Compact the conversation or start a new one.",
	"tool_calling_unsupported_by_host": "This OpenAI-compatible account records that its host does not support tool calling, and agents need tools. No request was sent. Choose a model or account that supports tools, or run the account probe again if the host has changed.",
	"conversation_id_missing":          "Gormlin prepared this request without its conversation's ID, which the ChatGPT subscription route needs. No request was sent. This is a defect in Gormlin; send again, or choose a model on another account.",
	"request_encoding_failed":          "Gormlin could not encode this conversation for the selected model. No request was sent. The adapter's preflight warning in the log has the exact cause.",

	"remote_model_prohibited_on_local_route": "Ollama reports this model runs remotely, but this route is local-only. No request was sent. Choose a local model or the cloud route.",
	"relay_cloud_disabled":                   "Ollama cloud features are disabled on the local server. No request was sent. Enable them in Ollama, or choose a local model.",
	"relay_cloud_status_unavailable":         "Gormlin could not read the local Ollama server's cloud status. No request was sent. Check that Ollama is running and reachable.",
}

// RefusalMessage returns the fixed sentence for a refusal reason code.
func RefusalMessage(reason string) (string, bool) {
	s, ok := refusalSentences[reason]
	return s, ok
}
