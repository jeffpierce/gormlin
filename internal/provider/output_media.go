package provider

import "github.com/jeffpierce/gormlin/internal/seam"

// ImageGenerationOffNotice is the exact sentence the operator sees when the
// account has not opted in to OpenAI hosted image generation.
const ImageGenerationOffNotice = "Image generation is off for this account — enable it in Admin → Providers."

const noFakeImages = "Never stand in for an image with a link, base64, ASCII art or a description presented as if an image were attached."

// useOfferedTool keeps these sentences about the model's own built-in image
// output only: a tool offered in the same request (an MCP image server, code
// execution that writes a picture, a browser screenshot) still makes images.
const useOfferedTool = "If the user asks for an image and a tool offered in this request can make it, use that tool; otherwise "

// OutputMediaInstructions is the host-authored truth about the model's own
// (built-in or provider-hosted) image output for one dispatch. It never claims
// a capability the route lacks, never hides one the operator can turn on, and
// never forbids an offered tool; native harnesses describe their own tools.
func OutputMediaInstructions(c seam.OutputMediaCapability) string {
	switch c.Images {
	case seam.OutputImagesAvailable:
		return "Gormlin image output: images you generate are saved by Gormlin and shown to the user inline in this chat, where they can open and download them. Do not repeat an image as a link or base64 after it is generated. " + noFakeImages
	case seam.OutputImagesOffForAccount:
		return "Gormlin image output: OpenAI's built-in image generation is turned off for the account this conversation uses (a per-account opt-in, because OpenAI bills generated images separately). Do not claim to generate an image natively, and do not say image generation is impossible in general. " +
			useOfferedTool + "answer with: \"" + ImageGenerationOffNotice + "\" " + noFakeImages
	case seam.OutputImagesModelUnsupported:
		return "Gormlin image output: the selected model has no built-in image generation on this route. " + useOfferedTool +
			"say so plainly and suggest a model that can: an OpenAI API model on the Responses route (GPT-5.4 or newer) on an account with image generation turned on in Admin → Providers, or a Gemini image model. " + noFakeImages
	case seam.OutputImagesRouteUnsupported:
		return "Gormlin image output: this model has no built-in image generation on this route. " + useOfferedTool +
			"say so plainly and suggest switching to an OpenAI API account with image generation turned on in Admin → Providers, or a Gemini image model. " + noFakeImages
	}
	return ""
}
