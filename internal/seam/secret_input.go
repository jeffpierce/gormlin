package seam

import "context"

// SecretInput is an ephemeral native operator question. The accepted dispatch
// supplies its identity and cancellation; this path never enters the tool
// registry, canonical tool output, transcript, or durable command receipt.
type SecretInputOption struct {
	Label       string
	Description string
}

type SecretInputQuestion struct {
	Question string
	Options  []SecretInputOption
}

type SecretInputAnswer struct {
	Outcome string
	Labels  []string
	Text    string
}

type SecretInputHandler func(context.Context, string, SecretInputQuestion) (SecretInputAnswer, error)
