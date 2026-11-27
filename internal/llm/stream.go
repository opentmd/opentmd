package llm

import (
	"fmt"
	"sort"
)

const (
	// MaxToolCallSlots bounds how many distinct tool-call indexes a stream may
	// open. MaxStreamDeltas bounds content/tool fragments per response.
	MaxToolCallSlots = 256
	MaxStreamDeltas  = 20000
)

type toolCallAccumulator struct {
	byIndex map[int]*ToolCall
}

func newToolCallAccumulator() *toolCallAccumulator {
	return &toolCallAccumulator{byIndex: map[int]*ToolCall{}}
}

func (a *toolCallAccumulator) add(d ToolCallDelta) error {
	tc := a.byIndex[d.Index]
	if tc == nil {
		if len(a.byIndex) >= MaxToolCallSlots {
			return &ProviderError{
				Code:    CodeTooManyToolSlots,
				Message: fmt.Sprintf("more than %d distinct tool-call slots", MaxToolCallSlots),
			}
		}
		tc = &ToolCall{}
		a.byIndex[d.Index] = tc
	}
	if d.ID != "" {
		tc.ID = d.ID
	}
	if d.Name != "" {
		tc.Name = d.Name
	}
	tc.Arguments += d.Arguments
	return nil
}

func (a *toolCallAccumulator) finish() []ToolCall {
	if len(a.byIndex) == 0 {
		return nil
	}
	idxs := make([]int, 0, len(a.byIndex))
	for i := range a.byIndex {
		idxs = append(idxs, i)
	}
	sort.Ints(idxs)
	out := make([]ToolCall, 0, len(idxs))
	for _, i := range idxs {
		out = append(out, *a.byIndex[i])
	}
	return out
}

// CollectStream reads a provider stream into a ChatResponse, forwarding text
// chunks to onChunk as they arrive (when no tool calls are detected yet).
func CollectStream(ch <-chan StreamChunk, onChunk func(string) error) (*ChatResponse, error) {
	var content string
	tools := newToolCallAccumulator()
	sawTool := false
	var usage Usage
	deltas := 0

	for chunk := range ch {
		if chunk.Error != nil {
			return nil, chunk.Error
		}
		if chunk.Usage.TotalTokens > 0 {
			usage = chunk.Usage
		}
		if chunk.ToolDelta != nil {
			deltas++
			sawTool = true
			if err := tools.add(*chunk.ToolDelta); err != nil {
				return nil, err
			}
		}
		if chunk.Content != "" {
			deltas++
			content += chunk.Content
			if onChunk != nil && !sawTool {
				if err := onChunk(chunk.Content); err != nil {
					return nil, err
				}
			}
		}
		if deltas > MaxStreamDeltas {
			return nil, &ProviderError{
				Code:    CodeTooManyDeltas,
				Message: fmt.Sprintf("more than %d stream fragments", MaxStreamDeltas),
			}
		}
		if chunk.Done {
			break
		}
	}

	return &ChatResponse{
		Content:   content,
		ToolCalls: tools.finish(),
		Usage:     usage,
	}, nil
}
