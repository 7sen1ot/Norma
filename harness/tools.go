package harness

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	"github.com/Autumn-27/norma/tool"
)

// execOne resolves, permission-checks, and runs a single tool call, returning a
// tool_result block and any extra messages the tool injects after its result
// (Result.Extra — e.g. the Skill tool's instructions message). It never panics;
// failures become error results. It is safe to call from the streaming
// executor's goroutines (read-only access to loop config; permission/hook
// callbacks are the host's responsibility to make safe).
func (l *loop) execOne(use llm.ContentBlock, scheduledSafe bool, emitProgress func(tool.ProgressInfo)) (llm.ContentBlock, []llm.Message) {
	t, ok := l.in.Tools.Get(use.Name)
	if !ok {
		return llm.ToolResultText(use.ID, fmt.Sprintf("Error: unknown tool %q", use.Name), true), nil
	}
	input, err := tool.PrepareInput(t, use.Input)
	if err != nil {
		return llm.ToolResultText(use.ID, "Error: invalid tool input: "+err.Error(), true), nil
	}
	if scheduledSafe && !t.IsConcurrencySafe(input) {
		return llm.ToolResultText(use.ID, "updated arguments require exclusive execution; submit a new call", true), nil
	}
	mode := l.in.PermissionMode
	if l.in.PermissionModeFunc != nil {
		mode = l.in.PermissionModeFunc()
	}
	pc := permission.Context{
		Mode: mode, WorkingDir: l.in.WorkingDir,
		Allowed: l.in.Allowed, Disallowed: l.in.Disallowed,
	}
	authorize := func(proposed json.RawMessage) (json.RawMessage, error) {
		for attempt := 0; attempt < 3; attempt++ {
			canonical, err := tool.PrepareInput(t, proposed)
			if err != nil {
				return nil, fmt.Errorf("Error: invalid tool input: %w", err)
			}
			if scheduledSafe && !t.IsConcurrencySafe(canonical) {
				return nil, fmt.Errorf("updated input requires exclusive execution; submit a new call")
			}
			decision := permission.Evaluate(l.ctx, permission.Request{
				ToolName: use.Name, Input: canonical,
				IsReadOnly:   t.IsReadOnly(canonical),
				ToolDecision: t.CheckPermissions(l.ctx, canonical, pc), Ctx: pc, Ask: l.in.CanUseTool,
			})
			if decision.Behavior != permission.Allow {
				message := decision.Message
				if message == "" {
					message = "denied"
				}
				return nil, fmt.Errorf("Tool call was not permitted: %s", message)
			}
			if len(decision.UpdatedInput) == 0 {
				return canonical, nil
			}
			replacement, err := tool.PrepareInput(t, decision.UpdatedInput)
			if err != nil {
				return nil, fmt.Errorf("permission updated input is invalid: %w", err)
			}
			if bytes.Equal(replacement, canonical) {
				return canonical, nil
			}
			proposed = replacement
		}
		return nil, fmt.Errorf("permission rewrites did not stabilize; submit corrected arguments")
	}
	stable := false
	for attempt := 0; attempt < 3; attempt++ {
		input, err = authorize(input)
		if err != nil {
			return llm.ToolResultText(use.ID, err.Error(), true), nil
		}
		if l.in.Hooks == nil {
			stable = true
			break
		}
		block, message, updated := l.in.Hooks.PreToolUse(l.ctx, use.Name, input)
		if block {
			return llm.ToolResultText(use.ID, "Blocked by hook: "+message, true), nil
		}
		if len(updated) == 0 {
			stable = true
			break
		}
		replacement, prepareErr := tool.PrepareInput(t, updated)
		if prepareErr != nil {
			return llm.ToolResultText(use.ID, "Error: hook updated input is invalid: "+prepareErr.Error(), true), nil
		}
		if bytes.Equal(replacement, input) {
			stable = true
			break
		}
		input = replacement
	}
	if !stable {
		return llm.ToolResultText(use.ID, "tool hook rewrites did not stabilize; submit corrected arguments", true), nil
	}

	tc := &tool.ToolContext{
		WorkingDir:     l.in.WorkingDir,
		AgentID:        l.in.AgentID,
		ToolUseID:      use.ID,
		Emit:           emitProgress,
		OutputDir:      l.in.ToolOutputDir,
		MaxOutputChars: l.in.MaxToolOutputChars,
		Tasks:          l.in.Tasks,
		Env:            l.in.BashEnv,
		OriginalInput:  append(json.RawMessage(nil), use.Input...),
	}
	// toolCtx carries the run's MaxDuration deadline, so a tool that overruns the
	// wall-clock budget is interrupted here (the turn loop then enters wrap-up). During
	// the wrap-up phase toolCtx is the live parent ctx, so settlement tools run freely.
	res, err := t.Call(l.toolCtx, input, tc)
	if err != nil {
		res = tool.Errorf("Error: " + err.Error())
	}
	// Global output cap at the single post-tool choke point: EVERY tool —
	// built-in, MCP, custom, host — is bounded here regardless of whether it
	// remembered to Capture itself, so no tool can overflow the context window
	// (the failure mode that motivated this net). CaptureOnce is idempotent:
	// output a tool already spilled/truncated carries a marker and is left
	// untouched, so this never double-truncates or double-spills.
	res = capOutput(tc, res)

	if l.in.Hooks != nil {
		raw, _ := json.Marshal(res.Flatten())
		l.in.Hooks.PostToolUse(l.ctx, use.Name, input, raw, res.IsError)
	}

	content := res.Content
	if len(content) == 0 {
		content = []llm.ContentBlock{llm.TextBlock("(no output)")}
	}
	return llm.ContentBlock{Type: llm.BlockToolResult, ToolUseID: use.ID, Content: content, IsError: res.IsError}, res.Extra
}

// capOutput runs every text block of a tool result through the idempotent
// output cap (tool.CaptureOnce). Non-text blocks pass through untouched. It is
// the one place that guarantees no tool's output — however constructed — can
// blow past the context budget.
func capOutput(tc *tool.ToolContext, res tool.Result) tool.Result {
	for i, b := range res.Content {
		if b.Type == llm.BlockText {
			res.Content[i].Text = tool.CaptureOnce(tc, b.Text)
		}
	}
	return res
}
