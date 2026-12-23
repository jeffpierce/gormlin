package ollama

import "testing"

func TestOllamaMCPArgumentTypes(t *testing.T) {
	for _, args := range []string{`{"action":"call","arguments":{"seed":2,"buy":{"grain":12}}}`, `{"action":"call","arguments":{"seed":"2","buy":{"grain":"12"}}}`} {
		d := newDoneReasonDecoder(nil)
		frame := `{"message":{"role":"assistant","tool_calls":[{"function":{"name":"mcp","arguments":` + args + `}}]},"done":false}`
		if err := chunkAll(t, d, frame, minimaxDoneFrame); err != nil {
			t.Fatal(err)
		}
		if len(d.out.ToolCalls) != 1 || string(d.out.ToolCalls[0].Arguments) != args {
			t.Fatalf("arguments changed: %s -> %+v", args, d.out.ToolCalls)
		}
	}
}
